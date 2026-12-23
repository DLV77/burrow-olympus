import AppKit
import CoreGraphics
import SwiftUI

// MARK: - Language and colours

private let hebrew: Bool = {
    let lang = ProcessInfo.processInfo.environment["BURROW_LANG"] ?? Locale.preferredLanguages.first ?? "en"
    return lang.hasPrefix("he") || lang.hasPrefix("iw")
}()
private func t(_ en: String, _ he: String) -> String { hebrew ? he : en }

private func dynamic(_ light: UInt32, _ dark: UInt32) -> Color {
    func rgb(_ v: UInt32) -> NSColor {
        NSColor(srgbRed: CGFloat(v >> 16 & 255) / 255, green: CGFloat(v >> 8 & 255) / 255, blue: CGFloat(v & 255) / 255, alpha: 1)
    }
    return Color(nsColor: NSColor(name: nil) { $0.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua ? rgb(dark) : rgb(light) })
}
private let ocean = dynamic(0x036056, 0x2FBFA9)
private let deep = Color(red: 0.01, green: 0.42, blue: 0.38)
private let ink = dynamic(0x0F2E33, 0xE6F1EF)
private let canvas = dynamic(0xF2F7F6, 0x0E1B1F)
private let card = dynamic(0xFFFFFF, 0x17282D)
private let green = Color(red: 0.07, green: 0.56, blue: 0.33)
private let amber = Color(red: 0.80, green: 0.45, blue: 0.02)
private let red = Color(red: 0.78, green: 0.18, blue: 0.16)
private let slate = Color(red: 0.33, green: 0.43, blue: 0.47)

let icons: [(key: String, symbol: String)] = [
    ("globe", "globe"), ("store", "storefront.fill"), ("work", "briefcase.fill"), ("person", "person.fill"),
    ("search", "magnifyingglass"), ("video", "play.rectangle.fill"), ("art", "paintpalette.fill"), ("mail", "envelope.fill"),
    ("game", "gamecontroller.fill"), ("book", "book.fill"),
]
let colors: [(key: String, hex: UInt32)] = [
    ("teal", 0x0B7A6E), ("blue", 0x2563C9), ("purple", 0x7A3FC4), ("pink", 0xC23A7E),
    ("red", 0xC4412F), ("orange", 0xC96A12), ("green", 0x2F8A3C), ("slate", 0x4A6069),
]
private func symbol(_ key: String?) -> String { icons.first { $0.key == key }?.symbol ?? "globe" }
private func shade(_ key: String?) -> Color {
    let v = colors.first { $0.key == key }?.hex ?? colors[0].hex
    return Color(red: Double(v >> 16 & 255) / 255, green: Double(v >> 8 & 255) / 255, blue: Double(v & 255) / 255)
}

// MARK: - The desk: one open profile at a time

@MainActor final class Desk: ObservableObject {
    static let shared = Desk()
    let store = Store.standard()

    @Published var settings = Settings()
    @Published var states: [String: ProfileState] = [:]
    @Published var problem: String?
    @Published private(set) var session: BrowserSession?
    @Published private(set) var up = false
    @Published private(set) var closing = false
    @Published private(set) var remaining: Int?
    private var damaged = false
    private var clock = IdleClock(minutes: 0, now: 0)
    private var pulse: Timer?
    private var lastSample: TimeInterval = 0
    private var started = Date()
    private var closeAsked = Date()
    private var quitting = false

    var warning: Bool { up && !closing && (remaining ?? 99) <= 30 }
    var clockText: String { let r = remaining ?? 0; return String(format: "%d:%02d", r / 60, r % 60) }
    private var uptime: TimeInterval { ProcessInfo.processInfo.systemUptime }

    func load() {
        do { settings = try store.load(); damaged = false } catch {
            damaged = true
            problem = t("profiles.json is damaged. Nothing was changed.", "הקובץ profiles.json פגום. שום דבר לא שונה.")
        }
        refresh()
    }

    func refresh() {
        var next: [String: ProfileState] = [:]
        for p in settings.profiles { next[p.id] = state(of: p, in: store) }
        states = next
    }

    private func save(_ s: Settings) {
        guard !damaged else { return }
        do { try store.save(s); settings = s; problem = nil } catch {
            problem = t("The list could not be saved.", "לא ניתן לשמור את הרשימה.")
        }
        refresh()
    }
    func put(_ p: Profile) {
        var s = settings
        if let i = s.profiles.firstIndex(where: { $0.id == p.id }) { s.profiles[i] = p } else { s.profiles.append(p) }
        save(s)
    }
    /// Off the list only. The folder, with its sign-ins, stays where it is.
    func forget(_ p: Profile) { var s = settings; s.profiles.removeAll { $0.id == p.id }; save(s) }
    func setIdle(_ minutes: Int) { var s = settings; s.idleMinutes = minutes; save(s) }

    func open(_ p: Profile) {
        guard session == nil, !quitting else { return }
        problem = nil
        guard let browser = findBrowser(settings.browser) else {
            problem = t("Google Chrome is not installed.", "דפדפן Google Chrome לא מותקן.")
            return
        }
        do { session = try BrowserSession(p, store: store, browser: browser) } catch BurrowError.inUse {
            problem = t("“\(p.title)” is already open elsewhere.", "הפרופיל „\(p.title)” כבר פתוח במקום אחר.")
            return refresh()
        } catch {
            problem = t("“\(p.title)” could not be opened.", "לא ניתן לפתוח את „\(p.title)”.")
            return refresh()
        }
        up = false; closing = false; started = Date(); remaining = nil
        let timer = Timer(timeInterval: 0.5, repeats: true) { [weak self] _ in Task { @MainActor in self?.tick() } }
        pulse = timer
        RunLoop.main.add(timer, forMode: .common)
    }

    func keepOpen() { clock.touch(uptime); remaining = clock.remaining(uptime); NSApp.dockTile.badgeLabel = nil }

    func close() {
        guard let s = session, !closing else { return }
        guard s.close() else {
            problem = t("This window could not be confirmed as ours. Close it in Chrome.", "לא ניתן לוודא שהחלון נפתח כאן. יש לסגור אותו בכרום.")
            return
        }
        closing = true; closeAsked = Date(); NSApp.dockTile.badgeLabel = nil
    }

    private func tick() {
        guard let s = session else { return }
        guard s.running else { return finished() }
        if closing {
            s.close()
            if Date().timeIntervalSince(closeAsked) > 20 {
                closing = false; s.resetClose(); keepOpen()
                problem = t("Chrome is waiting for an answer in its window.", "דפדפן Chrome מחכה לתשובה בחלון שלו.")
            }
            return
        }
        if !up {
            if s.ready { up = true; clock = IdleClock(minutes: settings.idleMinutes, now: uptime); lastSample = uptime; refresh() }
            else if Date().timeIntervalSince(started) > 40 { problem = t("Chrome did not open its window.", "דפדפן Chrome לא פתח חלון."); close() }
            return
        }
        // Only the time since the last key or mouse event, and only while our window is in front. Never what was typed.
        let now = uptime, gap = min(1.5, max(0, now - lastSample))
        lastSample = now
        if NSWorkspace.shared.frontmostApplication?.processIdentifier == s.pid {
            let kinds: [CGEventType] = [.keyDown, .leftMouseDown, .rightMouseDown, .otherMouseDown, .scrollWheel,
                                        .mouseMoved, .leftMouseDragged, .rightMouseDragged, .otherMouseDragged]
            if kinds.contains(where: {
                let age = CGEventSource.secondsSinceLastEventType(.combinedSessionState, eventType: $0)
                return age.isFinite && age >= 0 && age < gap
            }) { keepOpen() }
        }
        let left = clock.remaining(now)
        if left != remaining { remaining = left; NSApp.dockTile.badgeLabel = warning ? clockText : nil }
        if left == 0 { close() }
    }

    private func finished() {
        pulse?.invalidate(); pulse = nil
        session = nil; up = false; closing = false; remaining = nil
        NSApp.dockTile.badgeLabel = nil
        refresh()
        if quitting { NSApp.reply(toApplicationShouldTerminate: true) }
    }

    func quit() -> NSApplication.TerminateReply {
        guard session != nil else { return .terminateNow }
        quitting = true
        close()
        DispatchQueue.main.asyncAfter(deadline: .now() + 15) {
            if self.session != nil { NSApp.reply(toApplicationShouldTerminate: true) }
        }
        return .terminateLater
    }
}

@MainActor final class Delegate: NSObject, NSApplicationDelegate {
    func applicationDidFinishLaunching(_ n: Notification) {
        Desk.shared.load()
        Net.shared.start()
        let a = CommandLine.arguments
        if let i = a.firstIndex(of: "--open"), i + 1 < a.count, let p = Desk.shared.settings.profiles.first(where: { $0.id == a[i + 1] }) {
            Desk.shared.open(p)
        }
    }
    func applicationShouldTerminateAfterLastWindowClosed(_ s: NSApplication) -> Bool { true }
    func applicationShouldTerminate(_ s: NSApplication) -> NSApplication.TerminateReply { Desk.shared.quit() }
    func applicationDidBecomeActive(_ n: Notification) { Desk.shared.refresh(); Net.shared.look() }
}

// MARK: - Your other computers (through the bundled `burrow` tool)

struct RemoteProfile: Decodable, Identifiable, Equatable {
    let id: String, title: String, state: String, open: Bool
    let icon: String?, color: String?
}
struct Computer: Decodable, Identifiable, Equatable {
    let name: String, os: String, ip: String, online: Bool, burrow: Bool, silent: Bool?, profiles: [RemoteProfile]
    var id: String { ip }
}
struct Tailnet: Decodable { let connected: Bool, problem: String?, name: String?, computers: [Computer] }

@MainActor final class Net: ObservableObject {
    static let shared = Net()
    @Published var tailnet: Tailnet?
    @Published var busy: Set<String> = []
    private var looking = false
    private var pulse: Timer?

    nonisolated static var tool: URL? { Bundle.main.url(forResource: "burrow", withExtension: nil) }

    private struct Failed: Error { let text: String }
    nonisolated private static func ask(_ args: [String]) throws -> Data {
        guard let tool else { throw Failed(text: "burrow") }
        let p = Process(), out = Pipe(), err = Pipe()
        p.executableURL = tool; p.arguments = args
        p.standardOutput = out; p.standardError = err; p.standardInput = FileHandle.nullDevice
        try p.run()
        let data = out.fileHandleForReading.readDataToEndOfFile()
        let said = String(decoding: err.fileHandleForReading.readDataToEndOfFile(), as: UTF8.self)
        p.waitUntilExit()
        guard p.terminationStatus == 0 else { throw Failed(text: said.replacingOccurrences(of: "burrow: ", with: "").trimmingCharacters(in: .whitespacesAndNewlines)) }
        return data
    }

    func start() {
        look()
        pulse = Timer.scheduledTimer(withTimeInterval: 20, repeats: true) { _ in Task { @MainActor in if NSApp.isActive { Net.shared.look() } } }
    }
    func look() {
        guard !looking else { return }
        looking = true
        Task.detached {
            let got = (try? Net.ask(["computers"])).flatMap { try? JSONDecoder().decode(Tailnet.self, from: $0) }
            await MainActor.run { self.looking = false; if let got { self.tailnet = got } }
        }
    }
    func act(_ verb: String, _ p: RemoteProfile, on c: Computer) {
        let key = c.ip + "/" + p.id
        guard busy.insert(key).inserted else { return }
        Task.detached {
            var problem: String?
            do { _ = try Net.ask([verb, p.id, "--on", c.ip]) } catch let e as Failed { problem = e.text } catch { problem = "burrow" }
            await MainActor.run { [problem] in
                self.busy.remove(key)
                if let problem { Desk.shared.problem = t("\(c.name): \(problem)", "המחשב \(c.name) השיב: \(problem)") }
                self.look()
            }
        }
    }
    func share(_ on: Bool) {
        guard busy.insert("share").inserted else { return }
        Task.detached {
            var problem: String?
            do { _ = try Net.ask(["share", on ? "on" : "off"]) } catch let e as Failed { problem = e.text } catch { problem = "burrow" }
            await MainActor.run { [problem] in
                self.busy.remove("share")
                Desk.shared.load()
                if let problem { Desk.shared.problem = t("Sharing: \(problem)", "השיתוף לא הופעל: \(problem)") }
                self.look()
            }
        }
    }
}

// MARK: - Screen

private struct Chip: View {
    let text: String, color: Color
    var body: some View {
        Text(text).font(.callout.weight(.semibold)).foregroundStyle(.white).lineLimit(1).fixedSize()
            .padding(.horizontal, 10).padding(.vertical, 4).background(color, in: Capsule())
    }
}

/// The same solid button whether the window is in front or not.
private struct Solid: ButtonStyle {
    var fill = ink.opacity(0.08), text = ink
    @Environment(\.isEnabled) private var enabled
    func makeBody(configuration: Configuration) -> some View {
        configuration.label.font(.body.weight(.semibold)).lineLimit(1).foregroundStyle(text)
            .padding(.horizontal, 14).frame(minHeight: 34)
            .background(fill, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            .contentShape(Rectangle()).opacity(enabled ? configuration.isPressed ? 0.75 : 1 : 0.4)
    }
}
extension ButtonStyle where Self == Solid {
    fileprivate static func solid(_ color: Color) -> Solid { Solid(fill: color, text: .white) }
    fileprivate static var soft: Solid { Solid() }
}

private struct Switch: ToggleStyle {
    @Environment(\.isEnabled) private var enabled
    func makeBody(configuration: Configuration) -> some View {
        HStack(spacing: 10) {
            configuration.label
            Button { configuration.isOn.toggle() } label: {
                Capsule().fill(configuration.isOn ? deep : ink.opacity(0.25)).frame(width: 44, height: 26)
                    .overlay(alignment: configuration.isOn ? .trailing : .leading) { Circle().fill(.white).padding(3) }
            }.buttonStyle(.plain)
        }
        .opacity(enabled ? 1 : 0.5).animation(.easeOut(duration: 0.15), value: configuration.isOn)
        .accessibilityRepresentation { Toggle(isOn: configuration.$isOn) { configuration.label } }
    }
}

private struct Tile: View {
    let icon: String?, color: String?
    var size: CGFloat = 46
    var body: some View {
        Image(systemName: symbol(icon)).font(.system(size: size * 0.44, weight: .semibold)).foregroundStyle(.white)
            .frame(width: size, height: size)
            .background(shade(color).gradient, in: RoundedRectangle(cornerRadius: size * 0.28, style: .continuous))
    }
}

private struct IconChoice: View {
    let symbol: String, on: Bool, color: Color
    let pick: () -> Void
    var body: some View {
        Button(action: pick) {
            Image(systemName: symbol).frame(width: 30, height: 30)
                .foregroundStyle(on ? Color.white : ink)
                .background(on ? color : ink.opacity(0.08), in: RoundedRectangle(cornerRadius: 8))
        }.buttonStyle(.plain)
    }
}

private struct ProfileCard: View {
    let p: Profile
    @ObservedObject var desk: Desk
    let edit: () -> Void
    private var mine: Bool { desk.session?.profile.id == p.id }
    private var state: ProfileState { desk.states[p.id] ?? .fresh }
    private var canOpen: Bool { desk.session == nil && (state == .ready || state == .fresh) }
    private var chip: (String, Color) {
        if mine { return desk.closing ? (t("Closing", "נסגר"), amber) : (t("Open", "פתוח"), deep) }
        switch state {
        case .ready: return (t("Ready", "מוכן"), green)
        case .fresh: return (t("New", "חדש"), slate)
        case .elsewhere: return (t("In use", "בשימוש"), amber)
        case .locked: return (t("Locked", "נעול"), red)
        }
    }
    private var site: String {
        let host = Store.cleanUrl(p.startUrl).flatMap { URL(string: $0)?.host } ?? t("Blank page", "דף ריק")
        return host.hasPrefix("www.") ? String(host.dropFirst(4)) : host
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            HStack(spacing: 12) {
                Tile(icon: p.icon, color: p.color)
                VStack(alignment: .leading, spacing: 3) {
                    Text(p.title).font(.title3.bold()).lineLimit(1).help(p.title)
                    HStack(spacing: 6) {
                        Text(site).lineLimit(1)
                        if let port = p.port { Label(String(port), systemImage: "bolt.fill").labelStyle(.titleAndIcon).fixedSize() }
                    }.font(.callout).foregroundStyle(.secondary)
                }
                Spacer(minLength: 8)
                Chip(text: chip.0, color: chip.1)
            }
            HStack(spacing: 10) {
                if mine {
                    Button { desk.close() } label: {
                        Label(t("Close", "סגירה"), systemImage: "xmark").frame(maxWidth: .infinity)
                    }.buttonStyle(.solid(red)).disabled(desk.closing)
                } else {
                    Button { desk.open(p) } label: {
                        Label(t("Open", "פתיחה"), systemImage: "arrow.up.forward.app.fill").frame(maxWidth: .infinity)
                    }.buttonStyle(.solid(deep)).disabled(!canOpen)
                }
                Menu {
                    Button(t("Edit", "עריכה"), systemImage: "pencil", action: edit).disabled(mine)
                    if let dir = try? desk.store.folder(of: p), FileManager.default.fileExists(atPath: dir.path) {
                        Button(t("Show folder", "הצגת התיקייה"), systemImage: "folder") { NSWorkspace.shared.activateFileViewerSelecting([dir]) }
                    }
                    if let port = p.port {
                        Button(t("Copy automation address", "העתקת כתובת לאוטומציה"), systemImage: "bolt") {
                            NSPasteboard.general.clearContents()
                            NSPasteboard.general.setString("http://127.0.0.1:\(port)", forType: .string)
                        }
                    }
                    Divider()
                    Button(t("Remove from list", "הסרה מהרשימה"), systemImage: "minus.circle") { desk.forget(p) }.disabled(mine)
                } label: { Image(systemName: "ellipsis") }
                    .menuStyle(.button).buttonStyle(.soft).menuIndicator(.hidden).fixedSize().accessibilityLabel(t("More", "עוד"))
            }
        }
        .padding(18).background(card, in: RoundedRectangle(cornerRadius: 18, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 18, style: .continuous).strokeBorder(mine ? ocean : .clear, lineWidth: 2))
        .shadow(color: .black.opacity(0.06), radius: 8, y: 2)
        .animation(.easeOut(duration: 0.2), value: mine)
    }
}

private struct Editor: View {
    @Environment(\.dismiss) private var dismiss
    @ObservedObject var desk: Desk
    let original: Profile?
    @State private var title = ""
    @State private var group = ""
    @State private var url = ""
    @State private var icon = "globe"
    @State private var color = "teal"
    @State private var auto = false
    private var name: String { title.trimmingCharacters(in: .whitespacesAndNewlines) }
    private var urlOk: Bool { url.trimmingCharacters(in: .whitespaces).isEmpty || Store.cleanUrl(url) != nil }

    var body: some View {
        VStack(alignment: .leading, spacing: 18) {
            HStack(spacing: 12) {
                Tile(icon: icon, color: color)
                Text(original == nil ? t("New profile", "פרופיל חדש") : t("Edit profile", "עריכת פרופיל")).font(.title2.bold())
            }
            Grid(alignment: .leading, horizontalSpacing: 14, verticalSpacing: 12) {
                GridRow { Text(t("Name", "שם")); words($title) }
                GridRow { Text(t("Group", "קבוצה")); words($group) }
                GridRow {
                    Text(t("Start page", "דף פתיחה"))
                    TextField("", text: $url, prompt: Text(verbatim: "example.com")).environment(\.layoutDirection, .leftToRight)
                        .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(urlOk ? .clear : red, lineWidth: 1.5))
                }
                GridRow {
                    Text(t("Icon", "סמל"))
                    HStack(spacing: 6) {
                        ForEach(icons, id: \.key) { i in
                            IconChoice(symbol: i.symbol, on: icon == i.key, color: shade(color)) { icon = i.key }.accessibilityLabel(i.key)
                        }
                    }
                }
                GridRow {
                    Text(t("Colour", "צבע"))
                    HStack(spacing: 8) {
                        ForEach(colors, id: \.key) { c in
                            Button { color = c.key } label: {
                                Circle().fill(shade(c.key)).frame(width: 26, height: 26)
                                    .overlay(Image(systemName: "checkmark").font(.caption.bold()).foregroundStyle(.white).opacity(color == c.key ? 1 : 0))
                            }.buttonStyle(.plain).accessibilityLabel(c.key)
                        }
                    }
                }
                GridRow { Text(t("Automation", "אוטומציה")); Toggle(isOn: $auto) { EmptyView() }.toggleStyle(Switch()).accessibilityLabel(t("Automation", "אוטומציה")) }
            }.textFieldStyle(.roundedBorder)
            HStack {
                Spacer()
                Button(t("Cancel", "ביטול")) { dismiss() }.keyboardShortcut(.cancelAction).buttonStyle(.soft)
                Button(t("Save", "שמירה")) { save() }.keyboardShortcut(.defaultAction).buttonStyle(.solid(deep))
                    .disabled(name.isEmpty || !urlOk)
            }
        }
        .padding(24).frame(width: 540).background(canvas).foregroundStyle(ink)
        .environment(\.layoutDirection, hebrew ? .rightToLeft : .leftToRight)
        .onAppear {
            guard let p = original else { color = colors[desk.settings.profiles.count % colors.count].key; return }
            title = p.title; group = p.group ?? ""; url = p.startUrl ?? ""
            icon = p.icon ?? "globe"; color = p.color ?? "teal"; auto = p.port != nil
        }
    }

    /// Right in Hebrew on every macOS: what .leading means in a mirrored window has changed between versions.
    private func words(_ value: Binding<String>) -> some View {
        TextField("", text: value).multilineTextAlignment(hebrew ? .trailing : .leading).environment(\.layoutDirection, .leftToRight)
    }

    private func save() {
        let all = desk.settings.profiles
        var p = original ?? Profile(id: Store.newId(for: name, taken: Set(all.map(\.id))), title: name)
        let g = group.trimmingCharacters(in: .whitespacesAndNewlines)
        p.title = name; p.group = g.isEmpty ? nil : g; p.startUrl = Store.cleanUrl(url); p.icon = icon; p.color = color
        p.port = auto ? (p.port ?? Store.newPort(taken: Set(all.compactMap(\.port)))) : nil
        desk.put(p)
        dismiss()
    }
}

private struct RemoteCard: View {
    let p: RemoteProfile, computer: Computer
    @ObservedObject var net: Net
    private var busy: Bool { net.busy.contains(computer.ip + "/" + p.id) }
    private var chip: (String, Color) {
        if busy { return (t("Working", "בביצוע"), amber) }
        if p.open { return (t("Open", "פתוח"), deep) }
        switch p.state {
        case "ready": return (t("Ready", "מוכן"), green)
        case "new": return (t("New", "חדש"), slate)
        case "in use": return (t("In use", "בשימוש"), amber)
        default: return (t("Locked", "נעול"), red)
        }
    }
    var body: some View {
        HStack(spacing: 12) {
            Tile(icon: p.icon, color: p.color, size: 38)
            Text(p.title).font(.headline).lineLimit(1).help(p.title)
            Spacer(minLength: 8)
            Chip(text: chip.0, color: chip.1)
            Button { net.act(p.open ? "close" : "open", p, on: computer) } label: {
                Image(systemName: p.open ? "xmark" : "arrow.up.forward.app.fill").frame(width: 22)
            }
            .buttonStyle(.solid(p.open ? red : deep))
            .disabled(busy || !(p.open || p.state == "ready" || p.state == "new"))
            .accessibilityLabel(p.open ? t("Close", "סגירה") : t("Open", "פתיחה"))
        }
        .padding(14).background(card, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
        .shadow(color: .black.opacity(0.06), radius: 8, y: 2)
    }
}

private struct ComputerSection: View {
    let c: Computer
    @ObservedObject var net: Net
    private var chip: (String, Color) {
        if !c.online { return (t("Off", "כבוי"), slate) }
        if c.burrow { return (t("Connected", "מחובר"), green) }
        return (c.silent == true ? t("No answer", "אין תשובה") : t("Not sharing", "לא משתף"), amber)
    }
    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                Image(systemName: c.os == "macOS" ? "laptopcomputer" : c.os == "windows" ? "pc" : "server.rack")
                Text(c.name).font(.headline).lineLimit(1)
                Chip(text: chip.0, color: chip.1)
            }.padding(.top, 10)
            if !c.profiles.isEmpty {
                LazyVGrid(columns: [GridItem(.adaptive(minimum: 300), spacing: 14, alignment: .top)], spacing: 14) {
                    ForEach(c.profiles) { p in RemoteCard(p: p, computer: c, net: net) }
                }
            }
        }
    }
}

private struct Agents: View {
    @Environment(\.dismiss) private var dismiss
    @State private var copied = ""
    private var tool: String { Net.tool?.path ?? "burrow" }
    private var rows: [(name: String, icon: String, text: String)] {
        let q = "'" + tool.replacingOccurrences(of: "'", with: "'\\''") + "'"
        let json = "{\n  \"mcpServers\": {\n    \"burrow\": { \"command\": \"\(tool)\", \"args\": [\"mcp\"] }\n  }\n}"
        return [("Claude Code", "terminal.fill", "claude mcp add --scope user burrow -- \(q) mcp"),
                ("Codex", "terminal.fill", "codex mcp add burrow -- \(q) mcp"),
                ("Gemini CLI", "terminal.fill", "gemini mcp add --scope user burrow \(q) mcp"),
                (t("Any MCP agent (JSON)", "סוכן אחר (JSON)"), "curlybraces", json)]
    }
    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack {
                Label(t("AI agents", "סוכני AI"), systemImage: "sparkles").font(.title2.bold())
                Spacer()
                Button(t("Done", "סיום")) { dismiss() }.keyboardShortcut(.cancelAction).buttonStyle(.soft)
            }
            ForEach(rows, id: \.name) { r in
                HStack(spacing: 12) {
                    Image(systemName: r.icon).frame(width: 34, height: 34).background(ocean.opacity(0.14), in: RoundedRectangle(cornerRadius: 9))
                    VStack(alignment: .leading, spacing: 3) {
                        Text(r.name).font(.headline)
                        Text(verbatim: r.text.components(separatedBy: .whitespacesAndNewlines).filter { !$0.isEmpty }.joined(separator: " "))
                            .font(.callout.monospaced()).foregroundStyle(.secondary).lineLimit(1).truncationMode(.middle)
                            .environment(\.layoutDirection, .leftToRight)
                    }
                    Spacer(minLength: 8)
                    Button {
                        NSPasteboard.general.clearContents(); NSPasteboard.general.setString(r.text, forType: .string); copied = r.name
                    } label: {
                        Label(copied == r.name ? t("Copied", "הועתק") : t("Copy", "העתקה"), systemImage: copied == r.name ? "checkmark" : "doc.on.doc")
                    }.buttonStyle(.soft)
                }.padding(12).background(card, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
            }
        }
        .padding(24).frame(width: 600).background(canvas).foregroundStyle(ink)
        .environment(\.layoutDirection, hebrew ? .rightToLeft : .leftToRight)
    }
}

private struct Editing: Identifiable { let id = UUID(); let profile: Profile? }

struct Home: View {
    @ObservedObject var desk = Desk.shared
    @ObservedObject var net = Net.shared
    @State private var editing: Editing?
    @State private var agents = false
    private var groups: [String] {
        var seen: [String] = []
        for p in desk.settings.profiles where !seen.contains(p.group ?? "") { seen.append(p.group ?? "") }
        return seen
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 14) {
                Image(nsImage: NSApp.applicationIconImage).resizable().frame(width: 52, height: 52)
                Text(verbatim: "Burrow Olympus").font(.title.bold())
                Spacer()
                Button { agents = true } label: { Label(t("AI agents", "סוכני AI"), systemImage: "sparkles") }.buttonStyle(.soft)
                Menu {
                    ForEach([5, 10, 30, 60, 0], id: \.self) { m in
                        Button { desk.setIdle(m) } label: {
                            if desk.settings.idleMinutes == m { Label(idleName(m), systemImage: "checkmark") } else { Text(idleName(m)) }
                        }
                    }
                } label: { Label(idleName(desk.settings.idleMinutes), systemImage: "timer") }
                    .menuStyle(.button).buttonStyle(.soft).menuIndicator(.hidden).fixedSize().disabled(desk.session != nil).help(t("Close when idle", "סגירה אחרי חוסר פעילות"))
                Button { editing = Editing(profile: nil) } label: { Label(t("New profile", "פרופיל חדש"), systemImage: "plus") }
                    .keyboardShortcut("n").buttonStyle(.solid(deep))
            }.padding(.bottom, 16)

            if let s = desk.session { strip(s) }
            if let problem = desk.problem {
                HStack {
                    Image(systemName: "exclamationmark.triangle.fill")
                    Text(problem).fixedSize(horizontal: false, vertical: true)
                    Spacer()
                    Button { desk.problem = nil } label: { Image(systemName: "xmark") }.buttonStyle(.plain).accessibilityLabel(t("Dismiss", "סגירת ההודעה"))
                }.padding(14).foregroundStyle(.white).background(amber, in: RoundedRectangle(cornerRadius: 12)).padding(.bottom, 10)
            }

            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    if desk.settings.profiles.isEmpty { empty }
                    ForEach(groups, id: \.self) { g in
                        if !g.isEmpty { Text(g).font(.headline).padding(.top, 6) }
                        LazyVGrid(columns: [GridItem(.adaptive(minimum: 300), spacing: 14, alignment: .top)], spacing: 14) {
                            ForEach(desk.settings.profiles.filter { ($0.group ?? "") == g }) { p in
                                ProfileCard(p: p, desk: desk) { editing = Editing(profile: p) }
                            }
                        }
                    }
                    if let n = net.tailnet { computers(n) }
                }.padding(.vertical, 6).padding(.horizontal, 2)
            }
        }
        .padding(24).frame(minWidth: 680, minHeight: 460).background(canvas).foregroundStyle(ink)
        .environment(\.layoutDirection, hebrew ? .rightToLeft : .leftToRight)
        .sheet(item: $editing) { Editor(desk: desk, original: $0.profile) }
        .sheet(isPresented: $agents) { Agents() }
    }

    private var empty: some View {
        VStack(spacing: 18) {
            HStack(spacing: -10) {
                ForEach([("store", "orange"), ("work", "blue"), ("video", "red"), ("art", "purple")], id: \.0) { Tile(icon: $0.0, color: $0.1, size: 64) }
            }
            Text(t("No profiles yet", "אין עדיין פרופילים")).font(.title2.bold())
        }.frame(maxWidth: .infinity).padding(.vertical, 50)
    }

    @ViewBuilder private func computers(_ n: Tailnet) -> some View {
        Divider().padding(.top, 14)
        HStack(spacing: 10) {
            Image(systemName: "network").font(.title3.bold())
            Text(t("My computers", "המחשבים שלי")).font(.title3.bold())
            if !n.connected { Chip(text: t("Tailscale is off", "אין חיבור ל־Tailscale"), color: red) }
            Spacer()
            if net.busy.contains("share") { ProgressView().controlSize(.small) }
            Toggle(t("Share this computer", "שיתוף המחשב הזה"), isOn: Binding(get: { desk.settings.share ?? false }, set: { net.share($0) }))
                .toggleStyle(Switch()).disabled(net.busy.contains("share") || (!n.connected && desk.settings.share != true))
        }.padding(.top, 6)
        ForEach(n.computers) { c in ComputerSection(c: c, net: net) }
    }

    private func idleName(_ m: Int) -> String {
        m == 0 ? t("Never close", "ללא סגירה") : t("\(m) min", "אחרי \(m) דקות")
    }

    private func strip(_ s: BrowserSession) -> some View {
        HStack(spacing: 14) {
            Tile(icon: s.profile.icon, color: s.profile.color, size: 34)
            Text(s.profile.title).font(.headline).lineLimit(1)
            if desk.closing || !desk.up { ProgressView().controlSize(.small) }
            Spacer()
            if desk.up, desk.remaining != nil, !desk.closing {
                Text(desk.clockText).font(.title2.monospacedDigit().bold()).environment(\.layoutDirection, .leftToRight)
                    .accessibilityLabel(t("Closes in", "נסגר בעוד"))
                Button(t("Keep open", "להשאיר פתוח")) { desk.keepOpen() }.buttonStyle(desk.warning ? Solid(fill: .white, text: red) : .soft)
            }
        }
        .padding(12).foregroundStyle(desk.warning ? .white : ink)
        .background(desk.warning ? AnyShapeStyle(red) : AnyShapeStyle(ocean.opacity(0.14)), in: RoundedRectangle(cornerRadius: 14))
        .padding(.bottom, 10).animation(.easeInOut(duration: 0.25), value: desk.warning)
    }
}

struct BurrowApp: App {
    @NSApplicationDelegateAdaptor(Delegate.self) private var delegate
    var body: some Scene {
        Window("Burrow Olympus", id: "desk") { Home() }.defaultSize(width: 860, height: 640).windowResizability(.contentMinSize)
    }
}

@main enum Main {
    @MainActor static func main() {
        if CommandLine.arguments.contains("--self-test") { exit(Tests.unit()) }
        if CommandLine.arguments.contains("--live-test") { exit(Tests.live()) }
        if let i = CommandLine.arguments.firstIndex(of: "--shot"), i + 1 < CommandLine.arguments.count { shot(CommandLine.arguments[i + 1]) }
        BurrowApp.main()
    }

    /// A picture of the window with made-up data, for the README. Nothing is read or written.
    @MainActor private static func shot(_ file: String) -> Never {
        let app = NSApplication.shared
        app.setActivationPolicy(.accessory)
        app.appearance = NSAppearance(named: ProcessInfo.processInfo.environment["BURROW_THEME"] == "dark" ? .darkAqua : .aqua)
        let business = t("Business", "עסק"), creative = t("Creative", "יצירה")
        Desk.shared.settings.profiles = [
            Profile(id: "shop", title: t("Online shop", "חנות אונליין"), group: business, icon: "store", color: "orange", startUrl: "https://www.etsy.com", port: 9300),
            Profile(id: "mail", title: t("Support inbox", "שירות לקוחות"), group: business, icon: "mail", color: "blue", startUrl: "https://mail.google.com"),
            Profile(id: "video", title: t("Video channel", "ערוץ וידאו"), group: creative, icon: "video", color: "red", startUrl: "https://studio.youtube.com", port: 9301),
            Profile(id: "design", title: t("Design", "עיצוב"), group: creative, icon: "art", color: "purple", startUrl: "https://www.canva.com"),
        ]
        Desk.shared.settings.share = true
        Desk.shared.states = ["shop": .ready, "mail": .elsewhere, "video": .ready, "design": .fresh]
        Net.shared.tailnet = Tailnet(connected: true, problem: nil, name: "studio-mac", computers: [
            Computer(name: "office-pc", os: "windows", ip: "100.64.0.2", online: true, burrow: true, silent: false, profiles: [
                RemoteProfile(id: "research", title: t("Research", "מחקר"), state: "in use", open: true, icon: "search", color: "green"),
                RemoteProfile(id: "books", title: t("Bookkeeping", "הנהלת חשבונות"), state: "ready", open: false, icon: "book", color: "pink"),
            ]),
        ])
        let part = ProcessInfo.processInfo.environment["BURROW_VIEW"]
        let size = part == nil ? NSSize(width: 860, height: 668) : part == "agents" ? NSSize(width: 600, height: 380) : NSSize(width: 540, height: 372)
        let root = part == "agents" ? AnyView(Agents()) : part == "editor" ? AnyView(Editor(desk: Desk.shared, original: Desk.shared.settings.profiles[0])) : AnyView(Home())
        let view = NSHostingView(rootView: root.frame(width: size.width, height: size.height, alignment: .top))
        let window = NSWindow(contentRect: NSRect(origin: .init(x: -5000, y: -5000), size: size), styleMask: .borderless, backing: .buffered, defer: false)
        window.contentView = view
        window.orderFrontRegardless()
        RunLoop.main.run(until: Date().addingTimeInterval(1.5))
        guard let bitmap = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: Int(size.width) * 2, pixelsHigh: Int(size.height) * 2, bitsPerSample: 8, samplesPerPixel: 4,
                                            hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0) else { exit(1) }
        bitmap.size = size
        view.cacheDisplay(in: view.bounds, to: bitmap)
        do { try bitmap.representation(using: .png, properties: [:])?.write(to: URL(fileURLWithPath: file)) } catch { exit(1) }
        exit(0)
    }
}
