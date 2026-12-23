import AppKit
import Foundation

// Everything that decides what may be opened, watched or closed. No UI and no network here.

struct Profile: Codable, Identifiable, Equatable {
    var id: String
    var title: String
    var group: String?
    var icon: String?
    var color: String?
    var startUrl: String?
    /// Set = Chrome listens for automation on 127.0.0.1:<port>. Not set = no port at all.
    var port: Int?
    /// Set = an existing profile folder somewhere else. Not set = <home>/profiles/<id>.
    var folder: String?
}

struct Settings: Codable, Equatable {
    var version = 1
    /// 0 = never close by itself.
    var idleMinutes = 5
    /// Set = another Chromium browser's executable.
    var browser: String?
    /// Your other Tailscale computers may use the profiles that have automation on.
    var share: Bool?
    var profiles: [Profile] = []

    init() {}
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        version = try c.decodeIfPresent(Int.self, forKey: .version) ?? 1
        idleMinutes = max(0, min(720, try c.decodeIfPresent(Int.self, forKey: .idleMinutes) ?? 5))
        browser = try c.decodeIfPresent(String.self, forKey: .browser)
        share = try c.decodeIfPresent(Bool.self, forKey: .share)
        profiles = try c.decodeIfPresent([Profile].self, forKey: .profiles) ?? []
    }
}

enum BurrowError: Error { case badProfile, badFolder, noBrowser, inUse, active, launch }

enum ProfileState: Equatable { case fresh, ready, elsewhere, locked }

struct Store {
    let home: URL
    var file: URL { home.appendingPathComponent("profiles.json") }

    static func standard() -> Store {
        if let custom = ProcessInfo.processInfo.environment["BURROW_OLYMPUS_HOME"], custom.hasPrefix("/") {
            return Store(home: URL(fileURLWithPath: custom, isDirectory: true))
        }
        return Store(home: FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent(".burrow-olympus", isDirectory: true))
    }

    /// A missing file is an empty list. A damaged file is an error, so it is never overwritten with an empty one.
    func load() throws -> Settings {
        guard FileManager.default.fileExists(atPath: file.path) else { return Settings() }
        return try JSONDecoder().decode(Settings.self, from: Data(contentsOf: file))
    }

    func save(_ settings: Settings) throws {
        try makePrivate(home)
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes]
        try encoder.encode(settings).write(to: file, options: .atomic)
        try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: file.path)
    }

    static func validId(_ id: String) -> Bool {
        id.range(of: "^[a-z0-9][a-z0-9-]{0,31}$", options: .regularExpression) != nil
    }

    static func newId(for title: String, taken: Set<String>) -> String {
        let ascii = title.lowercased().map { $0.isASCII && ($0.isLetter || $0.isNumber) ? $0 : "-" }
        var base = String(ascii).split(separator: "-").joined(separator: "-")
        base = String(base.prefix(26)).trimmingCharacters(in: CharacterSet(charactersIn: "-"))
        if base.isEmpty { base = "profile" }
        var id = base, n = 2
        while taken.contains(id) { id = "\(base)-\(n)"; n += 1 }
        return id
    }

    static func newPort(taken: Set<Int>) -> Int? { (9300...9399).first { !taken.contains($0) } }

    /// Only http(s), so a profile file can never start a script or a local file.
    static func cleanUrl(_ text: String?) -> String? {
        guard var t = text?.trimmingCharacters(in: .whitespacesAndNewlines), !t.isEmpty else { return nil }
        if !t.contains("://") { t = "https://" + t }
        guard let u = URL(string: t), let s = u.scheme?.lowercased(), s == "https" || s == "http",
              let host = u.host, !host.isEmpty else { return nil }
        return u.absoluteString
    }

    /// The profile's folder. The everyday browser's own folder is always refused.
    func folder(of p: Profile) throws -> URL {
        guard Store.validId(p.id) else { throw BurrowError.badProfile }
        guard let custom = p.folder else {
            return home.appendingPathComponent("profiles", isDirectory: true).appendingPathComponent(p.id, isDirectory: true)
        }
        let url = URL(fileURLWithPath: (custom as NSString).expandingTildeInPath, isDirectory: true).standardizedFileURL
        let real = url.resolvingSymlinksInPath().path.lowercased()
        let everyday = FileManager.default.homeDirectoryForCurrentUser
            .appendingPathComponent("Library/Application Support").resolvingSymlinksInPath().path.lowercased()
        let refused = ["google/chrome", "chromium", "bravesoftware", "microsoft edge"].map { everyday + "/" + $0 }
        guard custom.hasPrefix("/") || custom.hasPrefix("~/"), real != "/",
              !refused.contains(where: { real == $0 || real.hasPrefix($0 + "/") }) else { throw BurrowError.badFolder }
        return url
    }

    func makePrivate(_ dir: URL) throws {
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
        var info = stat()
        guard lstat(dir.path, &info) == 0, info.st_mode & S_IFMT == S_IFDIR, info.st_uid == getuid() else { throw BurrowError.badFolder }
    }
}

// MARK: - Who is using a folder

enum Lock: Equatable { case free, running(Int32), unknown }

func hostName() -> String {
    var buffer = [CChar](repeating: 0, count: 256)
    gethostname(&buffer, 255)
    return String(cString: buffer)
}

func alive(_ pid: Int32) -> Bool { pid > 1 && (kill(pid, 0) == 0 || errno == EPERM) }

/// Chrome marks a folder in use with a link named SingletonLock → "<host>-<pid>".
func readLock(_ dir: URL, host: String = hostName()) -> Lock {
    let path = dir.appendingPathComponent("SingletonLock").path
    guard let raw = try? FileManager.default.destinationOfSymbolicLink(atPath: path) else {
        var info = stat()
        return lstat(path, &info) == 0 ? .unknown : .free
    }
    guard let tail = raw.split(separator: "-").last, let pid = Int32(tail), pid > 1, raw == "\(host)-\(pid)" else { return .unknown }
    return alive(pid) ? .running(pid) : .free
}

func commandLine(_ pid: Int32) -> String {
    let p = Process(), pipe = Pipe()
    p.executableURL = URL(fileURLWithPath: "/bin/ps")
    p.arguments = ["-ww", "-p", String(pid), "-o", "command="]
    p.standardOutput = pipe
    p.standardError = FileHandle.nullDevice
    guard (try? p.run()) != nil else { return "" }
    let data = pipe.fileHandleForReading.readDataToEndOfFile()
    p.waitUntilExit()
    return String(decoding: data, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
}

/// Exactly this flag: "…/a1" never matches "…/a10".
func hasFlag(_ command: String, _ flag: String) -> Bool { (command + " ").contains(" " + flag + " ") }

func state(of p: Profile, in store: Store) -> ProfileState {
    guard let dir = try? store.folder(of: p) else { return .locked }
    switch readLock(dir) {
    case .running: return .elsewhere
    case .unknown: return .locked
    case .free: return FileManager.default.fileExists(atPath: dir.path) ? .ready : .fresh
    }
}

func findBrowser(_ custom: String?) -> URL? {
    let home = FileManager.default.homeDirectoryForCurrentUser.path
    let known = ["/Applications", home + "/Applications"].flatMap {
        ["\($0)/Google Chrome.app/Contents/MacOS/Google Chrome", "\($0)/Chromium.app/Contents/MacOS/Chromium"]
    }
    return ((custom.map { [$0] }) ?? known).first { FileManager.default.isExecutableFile(atPath: $0) }.map { URL(fileURLWithPath: $0) }
}

func arguments(for p: Profile, dir: URL) -> [String] {
    var a = ["--user-data-dir=" + dir.path, "--profile-directory=Default", "--no-first-run", "--no-default-browser-check",
             "--disable-background-mode"]
    if let port = p.port, (1024...65535).contains(port) {
        a += ["--remote-debugging-port=\(port)", "--remote-debugging-address=127.0.0.1"]
    }
    return a + [Store.cleanUrl(p.startUrl) ?? "about:blank"]
}

// MARK: - Idle time

struct IdleClock {
    let limit: TimeInterval
    private(set) var last: TimeInterval
    init(minutes: Int, now: TimeInterval) { limit = TimeInterval(minutes * 60); last = now }
    var enabled: Bool { limit > 0 }
    mutating func touch(_ now: TimeInterval) { last = now }
    /// Whole seconds left; nil = never closes by itself.
    func remaining(_ now: TimeInterval) -> Int? { enabled ? Int(ceil(min(limit, max(0, limit - (now - last))))) : nil }
}

// MARK: - One browser this app started

final class BrowserSession {
    let profile: Profile
    let dir: URL
    let process: Process
    private var asked: Date?

    var pid: Int32 { process.processIdentifier }
    var running: Bool { process.isRunning }
    /// The folder is marked with our own process, so the window is really up and really ours.
    var ready: Bool { running && readLock(dir) == .running(pid) }

    init(_ p: Profile, store: Store, browser: URL) throws {
        let folder = try store.folder(of: p)
        try store.makePrivate(folder)
        guard readLock(folder) == .free else { throw BurrowError.inUse }
        profile = p
        dir = folder
        process = Process()
        process.executableURL = browser
        process.arguments = arguments(for: p, dir: folder)
        process.standardInput = FileHandle.nullDevice
        process.standardOutput = FileHandle.nullDevice
        process.standardError = FileHandle.nullDevice
        do { try process.run() } catch { throw BurrowError.launch }
    }

    /// Asks our own Chrome to quit, the way ⌘Q does, and once more after 9 seconds. Never a forced kill.
    @discardableResult func close() -> Bool {
        guard running, hasFlag(commandLine(pid), "--user-data-dir=" + dir.path) else { return false }
        if asked == nil {
            asked = Date()
            if NSRunningApplication(processIdentifier: pid)?.terminate() != true { process.terminate() }
        } else if Date().timeIntervalSince(asked!) > 9 {
            process.terminate()
        }
        return true
    }
    func resetClose() { asked = nil }
}

// MARK: - Tests (Burrow --self-test, Burrow --live-test)

enum Tests {
    static func check(_ ok: Bool, _ name: String, _ failed: inout Int) {
        print((ok ? "ok    " : "FAIL  ") + name)
        if !ok { failed += 1 }
    }

    static func unit() -> Int32 {
        var bad = 0
        let fm = FileManager.default
        let root = fm.temporaryDirectory.appendingPathComponent("burrow-test-\(getpid())", isDirectory: true)
        defer { try? fm.removeItem(at: root) }
        let store = Store(home: root)

        check((try? store.load()) == Settings(), "no file = empty list", &bad)
        var s = Settings()
        s.profiles = [Profile(id: "work", title: "Work", startUrl: "https://example.com", port: 9300)]
        try? store.save(s)
        check((try? store.load()) == s, "saved list reads back", &bad)
        let mode = (try? fm.attributesOfItem(atPath: store.file.path)[.posixPermissions]) as? Int
        check(mode == 0o600, "list readable by this user only", &bad)
        try? Data("{broken".utf8).write(to: store.file)
        check((try? store.load()) == nil, "damaged file is an error, not an empty list", &bad)
        let small = try? JSONDecoder().decode(Settings.self, from: Data(#"{"profiles":[{"id":"a","title":"A"}]}"#.utf8))
        check(small?.idleMinutes == 5 && small?.profiles.count == 1, "short hand-written file works", &bad)

        check(Store.newId(for: "My Shop!", taken: []) == "my-shop", "id from a name", &bad)
        check(Store.newId(for: "החנות שלי", taken: ["profile"]) == "profile-2", "id from a Hebrew name", &bad)
        check(Store.newPort(taken: [9300, 9301]) == 9302, "next free port", &bad)
        check(Store.cleanUrl("etsy.com") == "https://etsy.com", "address without https", &bad)
        check(Store.cleanUrl("file:///etc/passwd") == nil && Store.cleanUrl("javascript:alert(1)") == nil, "only web addresses", &bad)

        let chrome = "~/Library/Application Support/Google/Chrome"
        check((try? store.folder(of: Profile(id: "x", title: "x", folder: chrome))) == nil, "everyday Chrome refused", &bad)
        check((try? store.folder(of: Profile(id: "x", title: "x", folder: chrome + "/Default"))) == nil, "inside everyday Chrome refused", &bad)
        check((try? store.folder(of: Profile(id: "../x", title: "x"))) == nil, "bad id refused", &bad)
        check((try? store.folder(of: Profile(id: "x", title: "x", folder: "/tmp/other")))?.path == "/tmp/other", "existing folder allowed", &bad)

        let dir = root.appendingPathComponent("profiles/work", isDirectory: true)
        try? fm.createDirectory(at: dir, withIntermediateDirectories: true)
        let link = dir.appendingPathComponent("SingletonLock").path
        func mark(_ to: String) { unlink(link); symlink(to, link) }
        check(readLock(dir, host: "h") == .free, "no lock = free", &bad)
        mark("h-\(getpid())"); check(readLock(dir, host: "h") == .running(getpid()), "running owner found", &bad)
        mark("h-999999"); check(readLock(dir, host: "h") == .free, "dead owner = free", &bad)
        mark("other-\(getpid())"); check(readLock(dir, host: "h") == .unknown, "other computer = locked", &bad)
        mark("my-mac-\(getpid())"); check(readLock(dir, host: "my-mac") == .running(getpid()), "host name with a dash", &bad)

        check(hasFlag("Chrome --user-data-dir=/a/b1 x", "--user-data-dir=/a/b1"), "flag found", &bad)
        check(!hasFlag("Chrome --user-data-dir=/a/b10 x", "--user-data-dir=/a/b1"), "similar folder is not ours", &bad)
        let plain = arguments(for: Profile(id: "a", title: "a"), dir: dir)
        check(!plain.contains { $0.contains("remote-debugging") } && plain.last == "about:blank", "no port unless asked", &bad)
        let auto = arguments(for: Profile(id: "a", title: "a", port: 9310), dir: dir)
        check(auto.contains("--remote-debugging-port=9310") && auto.contains("--remote-debugging-address=127.0.0.1"), "port on this computer only", &bad)

        var clock = IdleClock(minutes: 5, now: 0)
        check(clock.remaining(0) == 300 && clock.remaining(270) == 30 && clock.remaining(400) == 0, "idle countdown", &bad)
        clock.touch(280)
        check(clock.remaining(290) == 290, "activity starts it again", &bad)
        check(IdleClock(minutes: 0, now: 0).remaining(1e9) == nil, "never close", &bad)

        print(bad == 0 ? "PASS" : "\(bad) FAILED")
        return bad == 0 ? 0 : 1
    }

    /// A real browser on a throw-away profile: open → ours → second open refused → port → close → gone.
    static func live() -> Int32 {
        var bad = 0
        let fm = FileManager.default
        let root = fm.temporaryDirectory.resolvingSymlinksInPath().appendingPathComponent("burrow-live-\(getpid())", isDirectory: true)
        defer { try? fm.removeItem(at: root) }
        let store = Store(home: root), p = Profile(id: "live", title: "Live", port: 9397)
        func wait(_ seconds: Double, _ done: () -> Bool) -> Bool {
            let end = Date().addingTimeInterval(seconds)
            while Date() < end { if done() { return true }; RunLoop.current.run(until: Date().addingTimeInterval(0.2)) }
            return done()
        }
        guard let browser = findBrowser(ProcessInfo.processInfo.environment["BURROW_BROWSER"]) else { print("FAIL  no Chrome"); return 1 }
        check(state(of: p, in: store) == .fresh, "new profile", &bad)
        guard let s = try? BrowserSession(p, store: store, browser: browser) else { print("FAIL  did not start"); return 1 }
        check(wait(40) { s.ready }, "window is up and ours", &bad)
        check(state(of: p, in: store) == .elsewhere, "shown as in use", &bad)
        check((try? BrowserSession(p, store: store, browser: browser)) == nil, "second open refused", &bad)
        var answered = false
        check(wait(20) {
            let done = DispatchSemaphore(value: 0)
            URLSession.shared.dataTask(with: URL(string: "http://127.0.0.1:9397/json/version")!) { _, r, _ in
                answered = (r as? HTTPURLResponse)?.statusCode == 200; done.signal()
            }.resume()
            _ = done.wait(timeout: .now() + 2)
            return answered
        }, "automation port answers", &bad)
        check(s.close(), "asked to close", &bad)
        check(wait(25) { if s.running { s.close() }; return !s.running }, "closed without force", &bad)
        check(state(of: p, in: store) == .ready, "free again", &bad)
        print(bad == 0 ? "PASS" : "\(bad) FAILED")
        return bad == 0 ? 0 : 1
    }
}
