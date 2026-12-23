// Burrow Olympus for Windows. Built with the C# compiler that is already part of Windows (see build.ps1).
using System;
using System.Collections;
using System.Collections.Generic;
using System.Diagnostics;
using System.Drawing;
using System.Drawing.Drawing2D;
using System.Globalization;
using System.IO;
using System.Linq;
using System.Runtime.InteropServices;
using System.Text;
using System.Text.RegularExpressions;
using System.Threading;
using System.Web.Script.Serialization;
using System.Windows.Forms;

class Profile {
    public string Id = "", Title = "", Group = "", Icon = "globe", Color = "teal", StartUrl = "", Folder = "";
    public int Port;
    public Dictionary<string, object> Raw = new Dictionary<string, object>();
}

// ---------------------------------------------------------------- the list on disk (same file as the Mac app and `burrow`)
class Store {
    public readonly string Home;
    public Dictionary<string, object> Root = new Dictionary<string, object>();
    public List<Profile> Profiles = new List<Profile>();
    public bool Damaged;
    public Store(string home) { Home = home; }
    public string FilePath { get { return Path.Combine(Home, "profiles.json"); } }

    public static Store Standard() {
        string h = Environment.GetEnvironmentVariable("BURROW_OLYMPUS_HOME");
        if (String.IsNullOrEmpty(h) || !Path.IsPathRooted(h)) h = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.UserProfile), ".burrow-olympus");
        return new Store(h);
    }

    static string Str(Dictionary<string, object> d, string k, string or) { object v; return d.TryGetValue(k, out v) && v is string ? (string)v : or; }
    static int Int(Dictionary<string, object> d, string k, int or) { object v; return d.TryGetValue(k, out v) && v is int ? (int)v : or; }

    // A missing file is an empty list. A damaged file is kept as it is and never overwritten.
    public void Load() {
        Damaged = false;
        var next = new Dictionary<string, object>();
        var list = new List<Profile>();
        if (File.Exists(FilePath)) {
            try {
                var json = new JavaScriptSerializer { MaxJsonLength = 8000000 };
                next = (Dictionary<string, object>)json.DeserializeObject(File.ReadAllText(FilePath, Encoding.UTF8));
                object rows;
                if (next.TryGetValue("profiles", out rows) && rows != null)
                    foreach (object o in (IEnumerable)rows) {
                        var d = (Dictionary<string, object>)o;
                        list.Add(new Profile { Raw = d, Id = Str(d, "id", ""), Title = Str(d, "title", ""), Group = Str(d, "group", ""), Icon = Str(d, "icon", "globe"),
                            Color = Str(d, "color", "teal"), StartUrl = Str(d, "startUrl", ""), Folder = Str(d, "folder", ""), Port = Int(d, "port", 0) });
                    }
            } catch { Damaged = true; return; }
        }
        Root = next; Profiles = list;
    }
    public int IdleMinutes { get { return Math.Max(0, Math.Min(720, Int(Root, "idleMinutes", 5))); } set { Root["idleMinutes"] = value; } }
    public bool Share { get { object v; return Root.TryGetValue("share", out v) && v is bool && (bool)v; } }
    public string Browser { get { return Str(Root, "browser", ""); } }

    static void Put(Dictionary<string, object> d, string k, string v) { if (String.IsNullOrEmpty(v)) d.Remove(k); else d[k] = v; }
    public void Save() {
        if (Damaged) throw new InvalidOperationException();
        Directory.CreateDirectory(Home);
        foreach (var p in Profiles) {
            p.Raw["id"] = p.Id; p.Raw["title"] = p.Title;
            Put(p.Raw, "group", p.Group); Put(p.Raw, "icon", p.Icon); Put(p.Raw, "color", p.Color); Put(p.Raw, "startUrl", p.StartUrl); Put(p.Raw, "folder", p.Folder);
            if (p.Port > 0) p.Raw["port"] = p.Port; else p.Raw.Remove("port");
        }
        Root["version"] = 1;
        Root["profiles"] = Profiles.Select(p => (object)p.Raw).ToArray();
        string tmp = FilePath + ".new";
        File.WriteAllText(tmp, new JavaScriptSerializer { MaxJsonLength = 8000000 }.Serialize(Root), new UTF8Encoding(false));
        if (File.Exists(FilePath)) File.Replace(tmp, FilePath, null); else File.Move(tmp, FilePath);
    }

    public static bool ValidId(string id) { return Regex.IsMatch(id, @"\A[a-z0-9][a-z0-9-]{0,31}\z"); }
    public string NewId(string title) {
        string b = Regex.Replace(title.ToLowerInvariant(), "[^a-z0-9]+", "-").Trim('-');
        if (b.Length > 26) b = b.Substring(0, 26).Trim('-');
        if (b == "") b = "profile";
        string id = b;
        for (int n = 2; Profiles.Any(p => p.Id == id); n++) id = b + "-" + n;
        return id;
    }
    public int NewPort() { for (int n = 9300; n < 9400; n++) if (!Profiles.Any(p => p.Port == n)) return n; return 0; }

    // Only http(s), so a profile file can never start a script or a local file.
    public static string CleanUrl(string text) {
        string t = (text ?? "").Trim();
        if (t == "") return "";
        if (!t.Contains("://")) t = "https://" + t;
        Uri u;
        return Uri.TryCreate(t, UriKind.Absolute, out u) && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" ? u.AbsoluteUri : "";
    }

    // The profile's folder. The everyday browser's own folder is always refused.
    public string FolderOf(Profile p) {
        if (!ValidId(p.Id)) throw new InvalidOperationException("id");
        if (p.Folder == "") return Path.Combine(Home, "profiles", p.Id);
        string f = p.Folder;
        if (f.StartsWith("~/") || f.StartsWith("~\\")) f = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.UserProfile), f.Substring(2));
        if (!Path.IsPathRooted(f)) throw new InvalidOperationException("folder");
        f = Path.GetFullPath(f).TrimEnd('\\');
        string local = Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData);
        foreach (string n in new[] { "Google\\Chrome", "Chromium", "BraveSoftware", "Microsoft\\Edge" }) {
            string e = Path.Combine(local, n);
            if (String.Equals(f, e, StringComparison.OrdinalIgnoreCase) || f.StartsWith(e + "\\", StringComparison.OrdinalIgnoreCase)) throw new InvalidOperationException("everyday");
        }
        if (Path.GetPathRoot(f).TrimEnd('\\') == f) throw new InvalidOperationException("folder");
        return f;
    }

    // Chrome holds <folder>\lockfile open, without sharing, for as long as it runs.
    public static bool InUse(string folder) {
        string f = Path.Combine(folder, "lockfile");
        if (!File.Exists(f)) return false;
        try { using (new FileStream(f, FileMode.Open, FileAccess.ReadWrite, FileShare.None)) return false; }
        catch (FileNotFoundException) { return false; }
        catch { return true; }
    }
    public string StateOf(Profile p) {
        try {
            string f = FolderOf(p);
            return InUse(f) ? "in use" : Directory.Exists(f) ? "ready" : "new";
        } catch { return "locked"; }
    }
}

// ---------------------------------------------------------------- idle time
class Idle {
    readonly long limit;
    long last;
    public Idle(int minutes, long now) { limit = minutes * 60000L; last = now; }
    public void Touch(long now) { last = now; }
    // Whole seconds left; -1 = never closes by itself.
    public int Left(long now) { return limit == 0 ? -1 : (int)((Math.Max(0, Math.Min(limit, limit - (now - last))) + 999) / 1000); }
}

// ---------------------------------------------------------------- the one browser this window opened
class Session {
    [StructLayout(LayoutKind.Sequential)] struct Stamp { public uint size, time; }
    delegate bool Each(IntPtr h, IntPtr x);
    [DllImport("user32.dll")] static extern bool GetLastInputInfo(ref Stamp info);
    [DllImport("user32.dll")] static extern IntPtr GetForegroundWindow();
    [DllImport("kernel32.dll")] public static extern long GetTickCount64();
    [DllImport("user32.dll")] static extern bool EnumWindows(Each cb, IntPtr x);
    [DllImport("user32.dll")] static extern uint GetWindowThreadProcessId(IntPtr h, out uint pid);
    [DllImport("user32.dll")] static extern bool IsWindowVisible(IntPtr h);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] static extern int GetClassName(IntPtr h, StringBuilder name, int max);
    [DllImport("user32.dll")] static extern bool PostMessage(IntPtr h, uint msg, IntPtr w, IntPtr l);

    public readonly Profile Role;
    public readonly string Folder;
    readonly Process child;
    readonly Idle idle;
    uint previous;
    public bool Closing;
    public DateTime Asked, Started = DateTime.UtcNow;

    public static string FindChrome(string custom) {
        var known = new List<string>();
        if (custom != "") known.Add(custom);
        else foreach (string v in new[] { "ProgramW6432", "ProgramFiles", "ProgramFiles(x86)", "LocalAppData" }) {
            string root = Environment.GetEnvironmentVariable(v);
            if (!String.IsNullOrEmpty(root)) known.Add(Path.Combine(root, "Google\\Chrome\\Application\\chrome.exe"));
        }
        return known.FirstOrDefault(File.Exists);
    }
    public static string Arguments(Profile p, string folder) {
        string a = "--user-data-dir=\"" + folder + "\" --profile-directory=Default --no-first-run --no-default-browser-check --disable-background-mode";
        if (p.Port >= 1024 && p.Port <= 65535) a += " --remote-debugging-port=" + p.Port + " --remote-debugging-address=127.0.0.1";
        string url = Store.CleanUrl(p.StartUrl);
        return a + " " + (url == "" ? "about:blank" : "\"" + url + "\"");
    }
    public Session(Store store, Profile p, string chrome) {
        Folder = store.FolderOf(p);
        if (Store.InUse(Folder)) throw new IOException("in use");
        Directory.CreateDirectory(Folder);
        child = Process.Start(new ProcessStartInfo(chrome, Arguments(p, Folder)) { UseShellExecute = false });
        if (child == null) throw new InvalidOperationException();
        Role = p;
        idle = new Idle(store.IdleMinutes, GetTickCount64());
    }
    // We hold the process we started, so its number can not pass to another program while we watch it.
    public bool Running { get { return !child.HasExited; } }
    public bool Up { get { return Running && Store.InUse(Folder) && Windows().Count > 0; } }

    List<IntPtr> Windows() {
        var found = new List<IntPtr>();
        EnumWindows(delegate(IntPtr h, IntPtr x) {
            uint owner; GetWindowThreadProcessId(h, out owner);
            var name = new StringBuilder(64); GetClassName(h, name, 64);
            if (owner == child.Id && IsWindowVisible(h) && name.ToString().StartsWith("Chrome_WidgetWin_")) found.Add(h);
            return true;
        }, IntPtr.Zero);
        return found;
    }
    // Only when the last key or mouse event was, and only while our window is in front. Never what was typed.
    public int Left() {
        var s = new Stamp { size = 8 };
        uint front; GetWindowThreadProcessId(GetForegroundWindow(), out front);
        bool known = GetLastInputInfo(ref s), moved = s.time != previous;
        previous = s.time;
        long now = GetTickCount64();
        if (!known || (moved && front == child.Id)) idle.Touch(now);
        return idle.Left(now);
    }
    public void Keep() { idle.Touch(GetTickCount64()); }
    // Like the X button on every window of ours. Never a forced kill.
    public void Close() {
        if (!Running) return;
        foreach (IntPtr h in Windows()) PostMessage(h, 0x0010, IntPtr.Zero, IntPtr.Zero);
        if (!Closing) Asked = DateTime.UtcNow;
        Closing = true;
    }
    public void Forget() { child.Dispose(); }
}

// ---------------------------------------------------------------- the `burrow` tool beside this program
static class Tool {
    public static string FilePath { get { return Path.Combine(AppDomain.CurrentDomain.BaseDirectory, "burrow.exe"); } }
    public static string Run(string args) {
        var info = new ProcessStartInfo(FilePath, args) { UseShellExecute = false, CreateNoWindow = true, RedirectStandardOutput = true, RedirectStandardError = true,
            StandardOutputEncoding = Encoding.UTF8, StandardErrorEncoding = Encoding.UTF8 };
        using (var p = Process.Start(info)) {
            string bad = "";
            p.ErrorDataReceived += delegate(object o, DataReceivedEventArgs e) { if (e.Data != null) bad += e.Data + " "; };
            p.BeginErrorReadLine();
            string ok = p.StandardOutput.ReadToEnd();
            p.WaitForExit();
            if (p.ExitCode != 0) throw new InvalidOperationException(bad.Replace("burrow: ", "").Trim());
            return ok;
        }
    }
    public static void Later(Control on, Func<string> work, Action<string, string> done) {
        ThreadPool.QueueUserWorkItem(delegate {
            string got = null, bad = null;
            try { got = work(); } catch (Exception e) { bad = e.Message; }
            try { on.BeginInvoke((Action)delegate { done(got, bad); }); } catch (InvalidOperationException) { }
        });
    }
}

// ---------------------------------------------------------------- look
static class Look {
    public static readonly bool Hebrew = Lang().StartsWith("he") || Lang().StartsWith("iw");
    static string Lang() { return Environment.GetEnvironmentVariable("BURROW_LANG") ?? CultureInfo.CurrentUICulture.Name; }
    public static string T(string en, string he) { return Hebrew ? he : en; }
    public static readonly bool Dark = IsDark();
    static bool IsDark() {
        string v = Environment.GetEnvironmentVariable("BURROW_THEME");
        if (v != null) return v == "dark";
        try { return (int)Microsoft.Win32.Registry.GetValue(@"HKEY_CURRENT_USER\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize", "AppsUseLightTheme", 1) == 0; } catch { return false; }
    }
    static Color C(int light, int dark) { return Color.FromArgb(255, Color.FromArgb(Dark ? dark : light)); }
    public static readonly Color Ink = C(0x0F2E33, 0xE6F1EF), Canvas = C(0xF2F7F6, 0x0E1B1F), Card = C(0xFFFFFF, 0x17282D), Soft = C(0x5D7377, 0x9DB3B2), Line = C(0xDDE8E6, 0x24393F),
        Plain = C(0xE1ECEA, 0x24393F), Strip = C(0xD6E8E5, 0x15383A);
    public static readonly Color Ocean = Color.FromArgb(3, 107, 97), Green = Color.FromArgb(18, 143, 84), Amber = Color.FromArgb(190, 105, 5), Red = Color.FromArgb(199, 46, 41), Slate = Color.FromArgb(84, 110, 120);
    public static readonly float Scale = Dpi();
    static float Dpi() { using (var g = Graphics.FromHwnd(IntPtr.Zero)) return g.DpiX / 96f; }
    public static int P(int px) { return (int)Math.Round(px * Scale); }
    public static Font F(float px, bool bold) { return new Font("Segoe UI", px * Scale, bold ? FontStyle.Bold : FontStyle.Regular, GraphicsUnit.Pixel); }
    static readonly bool Fluent = new Font("Segoe Fluent Icons", 10).Name == "Segoe Fluent Icons";
    public static Font G(float px) { return new Font(Fluent ? "Segoe Fluent Icons" : "Segoe MDL2 Assets", px * Scale, FontStyle.Regular, GraphicsUnit.Pixel); }
    public static readonly string[] Icons = { "globe", "store", "work", "person", "search", "video", "art", "mail", "game", "book" };
    static readonly string[] glyphs = { "\uE774", "\uE719", "\uE821", "\uE77B", "\uE721", "\uE714", "\uE790", "\uE715", "\uE7FC", "\uE8F1" };
    public static string Glyph(string k) { return glyphs[Math.Max(0, Array.IndexOf(Icons, k))]; }
    public static readonly string[] Colors = { "teal", "blue", "purple", "pink", "red", "orange", "green", "slate" };
    static readonly int[] tints = { 0x0B7A6E, 0x2563C9, 0x7A3FC4, 0xC23A7E, 0xC4412F, 0xC96A12, 0x2F8A3C, 0x4A6069 };
    public static Color Tint(string k) { return Color.FromArgb(255, Color.FromArgb(tints[Math.Max(0, Array.IndexOf(Colors, k))])); }
    public static GraphicsPath Round(Rectangle r, int radius) {
        int d = Math.Max(1, Math.Min(radius * 2, Math.Min(r.Width, r.Height)));
        var p = new GraphicsPath();
        p.AddArc(r.X, r.Y, d, d, 180, 90); p.AddArc(r.Right - d, r.Y, d, d, 270, 90); p.AddArc(r.Right - d, r.Bottom - d, d, d, 0, 90); p.AddArc(r.X, r.Bottom - d, d, d, 90, 90);
        p.CloseFigure();
        return p;
    }
    public static void Fill(Graphics g, Rectangle r, int radius, Color c) {
        g.SmoothingMode = SmoothingMode.AntiAlias;
        using (var p = Round(r, radius)) using (var b = new SolidBrush(c)) g.FillPath(b, p);
    }
    public static void Text(Graphics g, string s, Font f, Rectangle r, Color c, bool centre, bool ltr = false) {
        var flags = TextFormatFlags.VerticalCenter | TextFormatFlags.SingleLine | TextFormatFlags.EndEllipsis | TextFormatFlags.NoPrefix | TextFormatFlags.NoPadding;
        if (Hebrew && !ltr) flags |= TextFormatFlags.RightToLeft;
        flags |= centre ? TextFormatFlags.HorizontalCenter : Hebrew ? TextFormatFlags.Right : TextFormatFlags.Left;
        TextRenderer.DrawText(g, s, f, r, c, flags);
    }
    public static int Width(string s, Font f) { return TextRenderer.MeasureText(s, f, new Size(9999, 99), TextFormatFlags.NoPadding | TextFormatFlags.SingleLine).Width; }
}

class Btn : Button {
    public string Glyph = "";
    public Color Fill = Look.Ocean, Fore = Color.White;
    bool over;
    public Btn(string glyph, string text, Color fill, EventHandler click) {
        Glyph = glyph; Text = text; Fill = fill; Fore = fill == Look.Plain ? Look.Ink : Color.White;
        SetStyle(ControlStyles.AllPaintingInWmPaint | ControlStyles.UserPaint | ControlStyles.OptimizedDoubleBuffer, true);
        FlatStyle = FlatStyle.Flat; FlatAppearance.BorderSize = 0; Cursor = Cursors.Hand; Font = Look.F(14, true); Height = Look.P(38);
        AccessibleName = text;
        if (click != null) Click += click;
    }
    public Btn Fit() { Width = Look.P(28) + (Glyph == "" ? 0 : Look.P(24)) + Look.Width(Text, Font); return this; }
    protected override void OnMouseEnter(EventArgs e) { over = true; Invalidate(); base.OnMouseEnter(e); }
    protected override void OnMouseLeave(EventArgs e) { over = false; Invalidate(); base.OnMouseLeave(e); }
    protected override void OnPaint(PaintEventArgs e) {
        var g = e.Graphics; g.Clear(Parent == null ? Look.Canvas : Parent.BackColor);
        Color f = Enabled ? (over ? ControlPaint.Light(Fill, 0.15f) : Fill) : Look.Plain, c = Enabled ? Fore : Look.Soft;
        var r = new Rectangle(0, 0, Width - 1, Height - 1);
        Look.Fill(g, r, Look.P(10), f);
        if (Focused && ShowFocusCues) using (var p = Look.Round(Rectangle.Inflate(r, -2, -2), Look.P(8))) using (var pen = new Pen(c, 1.5f)) g.DrawPath(pen, p);
        using (var gf = Look.G(16)) {
            if (Text == "") { Look.Text(g, Glyph, gf, r, c, true, true); return; }
            int tw = Look.Width(Text, Font), gw = Glyph == "" ? 0 : Look.P(24), x = (Width - tw - gw) / 2;
            if (gw > 0) Look.Text(g, Glyph, gf, new Rectangle(Look.Hebrew ? x + tw + Look.P(4) : x, 0, Look.P(20), Height), c, true, true);
            Look.Text(g, Text, Font, new Rectangle(Look.Hebrew ? x : x + gw, 0, tw + 2, Height), c, true);
        }
    }
}

// Rounded card; positions inside are written left-to-right and mirrored for Hebrew.
class Card : Panel {
    public Action<Graphics, Card> Draw;
    public Color Fill = Look.Card, Edge = Color.Empty;
    public Card() { DoubleBuffered = true; ResizeRedraw = true; BackColor = Look.Card; }
    public Rectangle R(int x, int y, int w, int h) { return new Rectangle(Look.Hebrew ? Width - x - w : x, y, w, h); }
    public void Put(Control c, int x, int y) { c.Location = R(x, y, c.Width, c.Height).Location; if (c.Parent != this) Controls.Add(c); }
    protected override void OnPaintBackground(PaintEventArgs e) {
        e.Graphics.Clear(Parent == null ? Look.Canvas : Parent.BackColor);
        var r = new Rectangle(0, 0, Width - 1, Height - 1);
        Look.Fill(e.Graphics, r, Look.P(16), Fill);
        using (var p = Look.Round(r, Look.P(16))) using (var pen = new Pen(Edge.IsEmpty ? Look.Line : Edge, Edge.IsEmpty ? 1 : 2.5f)) e.Graphics.DrawPath(pen, p);
    }
    protected override void OnPaint(PaintEventArgs e) { if (Draw != null) Draw(e.Graphics, this); }
    public void Tile(Graphics g, string icon, string color, int x, int y, int size) {
        var r = R(x, y, size, size);
        Look.Fill(g, r, size * 28 / 100, Look.Tint(color));
        using (var f = Look.G(size * 0.46f / Look.Scale)) Look.Text(g, Look.Glyph(icon), f, new Rectangle(r.X + 1, r.Y + 1, r.Width, r.Height), Color.White, true, true);
    }
    // Drawn from the far side; returns its width.
    public int Chip(Graphics g, string text, Color c, int far, int y) {
        using (var f = Look.F(12.5f, true)) {
            int w = Look.Width(text, f) + Look.P(20);
            var r = R(Width - far - w, y, w, Look.P(24));
            Look.Fill(g, r, Look.P(12), c);
            Look.Text(g, text, f, r, Color.White, true);
            return w;
        }
    }
}

class Dialog : Form {
    public Dialog(string title, int w, int h) {
        Text = title; ClientSize = new Size(Look.P(w), Look.P(h)); FormBorderStyle = FormBorderStyle.FixedDialog; MaximizeBox = MinimizeBox = ShowInTaskbar = false;
        StartPosition = FormStartPosition.CenterParent; BackColor = Look.Canvas; ForeColor = Look.Ink; Font = Look.F(14, false); AutoScaleMode = AutoScaleMode.None;
        if (Look.Hebrew) RightToLeft = RightToLeft.Yes;
    }
    public T Put<T>(T c, int x, int y, int w, int h) where T : Control {
        c.Bounds = new Rectangle(Look.Hebrew ? ClientSize.Width - Look.P(x) - Look.P(w) : Look.P(x), Look.P(y), Look.P(w), Look.P(h)); Controls.Add(c); return c;
    }
    public void Say(string text, int x, int y, int w, int h) {
        Put(new Label { Text = text, AutoEllipsis = true, TextAlign = ContentAlignment.MiddleLeft }, x, y, w, h);
    }
}

class Editor : Dialog {
    string icon, color;
    public Editor(Store store, Profile p, bool fresh) : base(fresh ? Look.T("New profile", "פרופיל חדש") : Look.T("Edit profile", "עריכת פרופיל"), 520, 372) {
        icon = p.Icon; color = p.Color;
        var paint = new List<Btn>();
        Func<string, int, TextBox> box = delegate(string text, int y) {
            return Put(new TextBox { Text = text, BorderStyle = BorderStyle.FixedSingle, BackColor = Look.Card, ForeColor = Look.Ink }, 130, y, 366, 30);
        };
        Say(Look.T("Name", "שם"), 24, 22, 100, 28); var name = box(p.Title, 24);
        Say(Look.T("Group", "קבוצה"), 24, 66, 100, 28); var group = box(p.Group, 68);
        Say(Look.T("Start page", "דף פתיחה"), 24, 110, 100, 28); var url = box(p.StartUrl, 112); url.RightToLeft = RightToLeft.No;
        Say(Look.T("Icon", "סמל"), 24, 158, 100, 32);
        Say(Look.T("Colour", "צבע"), 24, 204, 100, 32);
        Action refresh = delegate {
            foreach (Btn b in paint) {
                string k = (string)b.Tag;
                if (Look.Icons.Contains(k)) { b.Fill = k == icon ? Look.Tint(color) : Look.Plain; b.Fore = k == icon ? Color.White : Look.Ink; }
                else b.Glyph = k == color ? "\uE73E" : "";
                b.Invalidate();
            }
        };
        for (int i = 0; i < Look.Icons.Length; i++) {
            string k = Look.Icons[i];
            var b = new Btn(Look.Glyph(k), "", Look.Plain, delegate { icon = k; refresh(); }) { Tag = k, AccessibleName = k };
            paint.Add(Put(b, 130 + i * 37, 158, 32, 32));
        }
        for (int i = 0; i < Look.Colors.Length; i++) {
            string k = Look.Colors[i];
            var b = new Btn("", "", Look.Tint(k), delegate { color = k; refresh(); }) { Tag = k, AccessibleName = k };
            paint.Add(Put(b, 130 + i * 37, 204, 32, 32));
        }
        Say(Look.T("Automation", "אוטומציה"), 24, 254, 100, 28);
        var auto = Put(new CheckBox { Checked = p.Port > 0, AccessibleName = Look.T("Automation", "אוטומציה") }, 130, 254, 30, 28);
        var save = Put(new Btn("", Look.T("Save", "שמירה"), Look.Ocean, null), 24, 312, 120, 38);
        var cancel = Put(new Btn("", Look.T("Cancel", "ביטול"), Look.Plain, null), 154, 312, 110, 38);
        cancel.DialogResult = DialogResult.Cancel; AcceptButton = save; CancelButton = cancel;
        EventHandler check = delegate { save.Enabled = name.Text.Trim() != "" && (url.Text.Trim() == "" || Store.CleanUrl(url.Text) != ""); save.Invalidate(); };
        name.TextChanged += check; url.TextChanged += check; check(null, null);
        save.Click += delegate {
            p.Title = name.Text.Trim(); p.Group = group.Text.Trim(); p.StartUrl = Store.CleanUrl(url.Text); p.Icon = icon; p.Color = color;
            p.Port = auto.Checked ? (p.Port > 0 ? p.Port : store.NewPort()) : 0;
            if (fresh) p.Id = store.NewId(p.Title);
            DialogResult = DialogResult.OK;
        };
        refresh();
    }
}

class Agents : Dialog {
    public Agents() : base(Look.T("AI agents", "סוכני AI"), 620, 344) {
        string q = "\"" + Tool.FilePath + "\"";
        string json = "{\r\n  \"mcpServers\": {\r\n    \"burrow\": { \"command\": \"" + Tool.FilePath.Replace("\\", "\\\\") + "\", \"args\": [\"mcp\"] }\r\n  }\r\n}";
        var rows = new[] {
            new[] { "Claude Code", "claude mcp add --scope user burrow -- " + q + " mcp" }, new[] { "Codex", "codex mcp add burrow -- " + q + " mcp" },
            new[] { "Gemini CLI", "gemini mcp add --scope user burrow " + q + " mcp" }, new[] { Look.T("Any MCP agent (JSON)", "סוכן אחר (JSON)"), json } };
        for (int i = 0; i < rows.Length; i++) {
            string name = rows[i][0], text = rows[i][1], line = Regex.Replace(text, @"\s+", " ");
            var c = Put(new Card(), 20, 18 + i * 78, 580, 68);
            c.Draw = delegate(Graphics g, Card me) {
                using (var f = Look.F(15, true)) Look.Text(g, name, f, me.R(Look.P(16), Look.P(10), Look.P(400), Look.P(24)), Look.Ink, false);
                using (var f = new Font("Consolas", 12.5f * Look.Scale, GraphicsUnit.Pixel)) Look.Text(g, line, f, me.R(Look.P(16), Look.P(36), Look.P(400), Look.P(20)), Look.Soft, false, true);
            };
            Btn b = null;
            b = new Btn("\uE8C8", Look.T("Copy", "העתקה"), Look.Plain, delegate { Clipboard.SetText(text); b.Glyph = "\uE73E"; b.Text = Look.T("Copied", "הועתק"); b.Invalidate(); });
            b.Width = Look.P(120); c.Put(b, c.Width - Look.P(14) - b.Width, Look.P(15));
        }
    }
}

// ---------------------------------------------------------------- the desk
class Desk : Form {
    readonly Store store;
    readonly Card strip = new Card { Fill = Look.Strip }, alert = new Card { Fill = Look.Amber };
    readonly Panel list = new Panel { AutoScroll = true, BackColor = Look.Canvas };
    readonly Btn add, agents, idle, keep;
    readonly System.Windows.Forms.Timer pulse = new System.Windows.Forms.Timer { Interval = 300 };
    readonly HashSet<string> busy = new HashSet<string>();
    public Dictionary<string, object> Net;
    Session session;
    bool up, quitting, looking;
    int left = -1, looked;
    string problem = "", drawn = "";

    public Desk(Store s) {
        store = s; store.Load();
        Text = "Burrow Olympus"; BackColor = Look.Canvas; ForeColor = Look.Ink; AutoScaleMode = AutoScaleMode.None; DoubleBuffered = true; ResizeRedraw = true;
        StartPosition = FormStartPosition.CenterScreen; ClientSize = new Size(Look.P(880), Look.P(660)); MinimumSize = new Size(Look.P(700), Look.P(480));
        try { Icon = Icon.ExtractAssociatedIcon(Application.ExecutablePath); } catch { }
        add = new Btn("\uE710", Look.T("New profile", "פרופיל חדש"), Look.Ocean, delegate { Edit(null); }).Fit();
        agents = new Btn("\uE99A", Look.T("AI agents", "סוכני AI"), Look.Plain, delegate { using (var d = new Agents()) d.ShowDialog(this); }).Fit();
        idle = new Btn("\uE916", "", Look.Plain, delegate { IdleMenu(); });
        keep = new Btn("", Look.T("Keep open", "להשאיר פתוח"), Look.Ocean, delegate { if (session != null) session.Keep(); }).Fit();
        strip.Controls.Add(keep); strip.Draw = DrawStrip;
        alert.Draw = delegate(Graphics g, Card c) { using (var f = Look.F(14, true)) Look.Text(g, problem, f, c.R(Look.P(16), 0, c.Width - Look.P(70), c.Height), Color.White, false); };
        var x = new Btn("\uE711", "", Look.Amber, delegate { Problem(""); }) { AccessibleName = Look.T("Dismiss", "סגירת ההודעה"), Width = Look.P(38) };
        alert.Controls.Add(x);
        alert.Resize += delegate { alert.Put(x, alert.Width - Look.P(44), Look.P(4)); };
        Controls.AddRange(new Control[] { add, agents, idle, strip, alert, list });
        if (store.Damaged) problem = Look.T("profiles.json is damaged. Nothing was changed.", "הקובץ profiles.json פגום. שום דבר לא שונה.");
        Resize += delegate { Arrange(); };
        pulse.Tick += delegate { Tick(); };
        FormClosing += Leaving;
        IdleName();
    }
    public void Start(string openId) {
        Shown += delegate {
            pulse.Start(); LookAround();
            var p = store.Profiles.FirstOrDefault(q => q.Id == openId);
            if (p != null) Open(p);
        };
        Activated += delegate { Rebuild(false); LookAround(); };
    }
    Rectangle Mirror(int x, int y, int w, int h) { return new Rectangle(Look.Hebrew ? ClientSize.Width - x - w : x, y, w, h); }

    protected override void OnPaint(PaintEventArgs e) {
        base.OnPaint(e);
        var g = e.Graphics; int m = Look.P(24), s = Look.P(48);
        if (Icon != null) using (var i = new Icon(Icon, 256, 256)) using (var b = i.ToBitmap()) { g.InterpolationMode = InterpolationMode.HighQualityBicubic; g.DrawImage(b, Mirror(m, Look.P(18), s, s)); }
        using (var f = Look.F(24, true)) Look.Text(g, "Burrow Olympus", f, Mirror(m + s + Look.P(12), Look.P(18), Look.P(240), s), Look.Ink, false, true);
    }

    public void Arrange() {
        int m = Look.P(24), w = ClientSize.Width - 2 * m, y = Look.P(23), x = ClientSize.Width - m;
        foreach (Btn b in new[] { add, idle, agents }) { x -= b.Width; b.Location = Mirror(x, y, b.Width, b.Height).Location; x -= Look.P(10); }
        y = Look.P(82);
        strip.Visible = session != null;
        if (strip.Visible) { strip.Bounds = new Rectangle(m, y, w, Look.P(58)); strip.Put(keep, w - Look.P(12) - keep.Width, Look.P(10)); y += Look.P(68); }
        alert.Visible = problem != "";
        if (alert.Visible) { alert.Bounds = new Rectangle(m, y, w, Look.P(46)); y += Look.P(56); }
        list.Bounds = new Rectangle(m - Look.P(4), y, w + Look.P(8) + Look.P(14), Math.Max(1, ClientSize.Height - y - Look.P(8)));
        Rebuild(true);
    }

    void DrawStrip(Graphics g, Card c) {
        if (session == null) return;
        bool warn = up && left >= 0 && left <= 30;
        Color ink = warn ? Color.White : Look.Ink;
        c.Tile(g, session.Role.Icon, session.Role.Color, Look.P(12), Look.P(12), Look.P(34));
        using (var f = Look.F(16, true)) Look.Text(g, session.Role.Title, f, c.R(Look.P(58), 0, Look.P(300), c.Height), ink, false);
        if (up && left >= 0 && !session.Closing) using (var f = Look.F(22, true))
            Look.Text(g, (left / 60) + ":" + (left % 60).ToString("00"), f, c.R(c.Width - keep.Width - Look.P(110), 0, Look.P(86), c.Height), ink, true, true);
    }

    void Problem(string text) { problem = text; Arrange(); }

    // ---- profiles
    string idleText(int m) { return m == 0 ? Look.T("Never close", "ללא סגירה") : Look.T(m + " min", "אחרי " + m + " דקות"); }
    void IdleName() { idle.Text = idleText(store.IdleMinutes); idle.Fit(); idle.Enabled = session == null; Arrange(); idle.Invalidate(); }
    void Show(ContextMenuStrip menu, Control at) { menu.RightToLeft = Look.Hebrew ? RightToLeft.Yes : RightToLeft.No; menu.Font = Look.F(14, false); menu.Show(at, new Point(0, at.Height + 4)); }
    void IdleMenu() {
        var menu = new ContextMenuStrip();
        foreach (int m in new[] { 5, 10, 30, 60, 0 }) {
            int pick = m;
            menu.Items.Add(new ToolStripMenuItem(idleText(m), null, delegate { store.IdleMinutes = pick; Save(); IdleName(); }) { Checked = store.IdleMinutes == m });
        }
        Show(menu, idle);
    }
    void Save() { try { store.Save(); } catch { Problem(Look.T("The list could not be saved.", "לא ניתן לשמור את הרשימה.")); } }
    void Edit(Profile p) {
        bool fresh = p == null;
        if (fresh) p = new Profile { Color = Look.Colors[store.Profiles.Count % Look.Colors.Length] };
        using (var d = new Editor(store, p, fresh)) if (d.ShowDialog(this) != DialogResult.OK) return;
        if (fresh) store.Profiles.Add(p);
        Save(); Rebuild(true);
    }
    void More(Profile p, Control at) {
        var menu = new ContextMenuStrip();
        bool mine = session != null && session.Role == p;
        menu.Items.Add(new ToolStripMenuItem(Look.T("Edit", "עריכה"), null, delegate { Edit(p); }) { Enabled = !mine });
        string folder = null; try { folder = store.FolderOf(p); } catch { }
        if (folder != null && Directory.Exists(folder)) menu.Items.Add(Look.T("Show folder", "הצגת התיקייה"), null, delegate { Process.Start("explorer.exe", "\"" + folder + "\""); });
        if (p.Port > 0) menu.Items.Add(Look.T("Copy automation address", "העתקת כתובת לאוטומציה"), null, delegate { Clipboard.SetText("http://127.0.0.1:" + p.Port); });
        menu.Items.Add(new ToolStripSeparator());
        // Off the list only. The folder, with its sign-ins, stays where it is.
        menu.Items.Add(new ToolStripMenuItem(Look.T("Remove from list", "הסרה מהרשימה"), null, delegate { store.Profiles.Remove(p); Save(); Rebuild(true); }) { Enabled = !mine });
        Show(menu, at);
    }
    void Open(Profile p) {
        if (session != null || quitting) return;
        problem = "";
        string chrome = Session.FindChrome(store.Browser);
        if (chrome == null) { Problem(Look.T("Google Chrome is not installed.", "דפדפן Google Chrome לא מותקן.")); return; }
        try { session = new Session(store, p, chrome); up = false; left = -1; }
        catch (IOException) { problem = Look.T("\"" + p.Title + "\" is already open elsewhere.", "הפרופיל \"" + p.Title + "\" כבר פתוח במקום אחר."); }
        catch { problem = Look.T("\"" + p.Title + "\" could not be opened.", "לא ניתן לפתוח את \"" + p.Title + "\"."); }
        IdleName();
    }
    void Tick() {
        if (++looked % 65 == 0 && ContainsFocus) LookAround();
        if (session == null) return;
        if (!session.Running) {
            session.Forget(); session = null; up = false; left = -1; strip.Fill = Look.Strip;
            if (quitting) { Close(); return; }
            IdleName(); return;
        }
        if (session.Closing) {
            if ((DateTime.UtcNow - session.Asked).TotalSeconds > 15) {
                session.Closing = false; session.Keep(); quitting = false;
                Problem(Look.T("Chrome is waiting for an answer in its window.", "דפדפן Chrome מחכה לתשובה בחלון שלו."));
            }
            return;
        }
        if (!up) {
            up = session.Up;
            if (up) { session.Keep(); Rebuild(true); }
            else if ((DateTime.UtcNow - session.Started).TotalSeconds > 40) session.Close();
            return;
        }
        int now = session.Left();
        if (now != left) {
            left = now;
            strip.Fill = left >= 0 && left <= 30 ? Look.Red : Look.Strip;
            keep.Fill = left >= 0 && left <= 30 ? Color.FromArgb(120, 20, 20) : Look.Ocean;
            keep.Visible = left >= 0;
            strip.Invalidate(true);
        }
        if (left == 0) { session.Close(); Rebuild(true); }
    }
    void Leaving(object o, FormClosingEventArgs e) {
        if (session == null || !session.Running || e.CloseReason == CloseReason.WindowsShutDown) return;
        e.Cancel = true; quitting = true;
        session.Close(); Rebuild(true);
    }

    // ---- other computers
    void LookAround() {
        if (looking || !File.Exists(Tool.FilePath)) return;
        looking = true;
        Tool.Later(this, delegate { return Tool.Run("computers"); }, delegate(string got, string bad) {
            looking = false;
            if (got == null) return;
            try { Net = (Dictionary<string, object>)new JavaScriptSerializer().DeserializeObject(got); } catch { return; }
            Rebuild(false);
        });
    }
    void Ask(string key, string args, Func<string, string> say) {
        if (!busy.Add(key)) return;
        Rebuild(true);
        Tool.Later(this, delegate { return Tool.Run(args); }, delegate(string got, string bad) {
            busy.Remove(key); store.Load();
            if (bad != null) Problem(say(bad)); else Rebuild(true);
            LookAround();
        });
    }

    // ---- the list
    static string S(object d, string k) { object v; return ((Dictionary<string, object>)d).TryGetValue(k, out v) && v != null ? v.ToString() : ""; }
    static bool B(object d, string k) { return S(d, k) == "True"; }
    static object[] L(object d, string k) { object v; return ((Dictionary<string, object>)d).TryGetValue(k, out v) && v is object[] ? (object[])v : new object[0]; }

    Card Put(Control c, int x, int y, int w, int h) {
        c.Bounds = new Rectangle(Look.Hebrew ? list.Width - Look.P(18) - x - w : x, y, w, h); list.Controls.Add(c); return c as Card;
    }
    void Heading(string glyph, string text, string chip, Color color, int y, int w, float size) {
        var row = new Card { Fill = Look.Canvas, Edge = Look.Canvas };
        row.Draw = delegate(Graphics g, Card c) {
            int x = 0;
            if (glyph != "") { using (var f = Look.G(18)) Look.Text(g, glyph, f, c.R(0, 0, Look.P(26), c.Height), Look.Ink, true, true); x = Look.P(34); }
            using (var f = Look.F(size, true)) {
                int tw = Look.Width(text, f) + 4;
                Look.Text(g, text, f, c.R(x, 0, tw, c.Height), Look.Ink, false);
                if (chip == "") return;
                using (var cf = Look.F(12.5f, true)) { int cw = Look.Width(chip, cf) + Look.P(20); c.Chip(g, chip, color, c.Width - x - tw - Look.P(12) - cw, Look.P(5)); }
            }
        };
        Put(row, 0, y, w, Look.P(34));
    }

    public void Rebuild(bool force) {
        string key = String.Join("|", store.Profiles.Select(p => p.Id + p.Title + store.StateOf(p))) + (Net == null ? "" : new JavaScriptSerializer().Serialize(Net));
        if (!force && key == drawn) return;
        drawn = key;
        if (list.Width < 50) return;
        int keepAt = -list.AutoScrollPosition.Y;
        list.SuspendLayout();
        list.AutoScrollPosition = Point.Empty;
        while (list.Controls.Count > 0) list.Controls[0].Dispose();
        int gap = Look.P(14), w = list.Width - Look.P(26), cols = Math.Max(1, (w + gap) / (Look.P(320) + gap)), cw = (w - (cols - 1) * gap) / cols, y = Look.P(4);
        if (store.Profiles.Count == 0) {
            var none = Put(new Card { Fill = Look.Canvas, Edge = Look.Canvas }, 0, y, w, Look.P(190));
            none.Draw = delegate(Graphics g, Card c) {
                string[] i = { "store", "work", "video", "art" }, k = { "orange", "blue", "red", "purple" };
                int s = Look.P(62), x0 = (c.Width - 4 * s - 3 * Look.P(8)) / 2;
                for (int n = 0; n < 4; n++) c.Tile(g, i[n], k[n], x0 + n * (s + Look.P(8)), Look.P(40), s);
                using (var f = Look.F(20, true)) Look.Text(g, Look.T("No profiles yet", "אין עדיין פרופילים"), f, new Rectangle(0, Look.P(120), c.Width, Look.P(34)), Look.Ink, true);
            };
            y += Look.P(200);
        }
        foreach (string group in store.Profiles.Select(p => p.Group).Distinct().ToList()) {
            if (group != "") { Heading("", group, "", Color.Empty, y, w, 16); y += Look.P(38); }
            int n = 0;
            foreach (Profile p in store.Profiles.Where(q => q.Group == group)) {
                Mine(p, (n % cols) * (cw + gap), y + (n / cols) * Look.P(142), cw);
                n++;
            }
            y += (n + cols - 1) / cols * Look.P(142) + Look.P(4);
        }
        if (Net != null) y = Computers(y, w, cols, cw, gap);
        list.ResumeLayout();
        list.AutoScrollPosition = new Point(0, keepAt);
    }

    void Mine(Profile p, int x, int y, int w) {
        bool mine = session != null && session.Role == p;
        string state = store.StateOf(p), site = Look.T("Blank page", "דף ריק");
        string url = Store.CleanUrl(p.StartUrl);
        if (url != "") site = Regex.Replace(new Uri(url).Host, "^www\\.", "");
        string text; Color color;
        if (mine) { text = session.Closing ? Look.T("Closing", "נסגר") : Look.T("Open", "פתוח"); color = session.Closing ? Look.Amber : Look.Ocean; }
        else StateChip(state, out text, out color);
        var c = Put(new Card { Edge = mine ? Look.Ocean : Color.Empty }, x, y, w, Look.P(130));
        c.Draw = delegate(Graphics g, Card me) {
            me.Tile(g, p.Icon, p.Color, Look.P(16), Look.P(16), Look.P(46));
            int chip = me.Chip(g, text, color, Look.P(16), Look.P(16)), tx = Look.P(74), tw = me.Width - tx - chip - Look.P(26);
            using (var f = Look.F(17, true)) Look.Text(g, p.Title, f, me.R(tx, Look.P(14), tw, Look.P(26)), Look.Ink, false);
            using (var f = Look.F(13.5f, false)) {
                int sw = Math.Min(Look.Width(site, f) + 4, me.Width - tx - Look.P(90));
                Look.Text(g, site, f, me.R(tx, Look.P(41), sw, Look.P(20)), Look.Soft, false);
                if (p.Port > 0) {
                    using (var gf = Look.G(12)) Look.Text(g, "\uE945", gf, me.R(tx + sw + Look.P(8), Look.P(41), Look.P(14), Look.P(20)), Look.Soft, true, true);
                    Look.Text(g, p.Port.ToString(), f, me.R(tx + sw + Look.P(24), Look.P(41), Look.P(44), Look.P(20)), Look.Soft, false, true);
                }
            }
        };
        var go = mine ? new Btn("\uE711", Look.T("Close", "סגירה"), Look.Red, delegate { session.Close(); Rebuild(true); }) { Enabled = !session.Closing }
                      : new Btn("\uE8A7", Look.T("Open", "פתיחה"), Look.Ocean, delegate { Open(p); }) { Enabled = session == null && (state == "ready" || state == "new") };
        go.AccessibleName = go.Text + " " + p.Title;
        go.Width = w - Look.P(16) * 2 - Look.P(48); c.Put(go, Look.P(16), Look.P(78));
        Btn more = null; more = new Btn("\uE712", "", Look.Plain, delegate { More(p, more); }) { AccessibleName = Look.T("More", "עוד") + " " + p.Title };
        more.Width = Look.P(40); c.Put(more, w - Look.P(16) - more.Width, Look.P(78));
    }

    static void StateChip(string state, out string text, out Color color) {
        text = Look.T("Locked", "נעול"); color = Look.Red;
        if (state == "ready") { text = Look.T("Ready", "מוכן"); color = Look.Green; }
        else if (state == "new") { text = Look.T("New", "חדש"); color = Look.Slate; }
        else if (state == "in use") { text = Look.T("In use", "בשימוש"); color = Look.Amber; }
    }

    int Computers(int y, int w, int cols, int cw, int gap) {
        bool on = B(Net, "connected"), share = store.Share, working = busy.Contains("share");
        y += Look.P(12);
        Put(new Panel { BackColor = Look.Line }, 0, y, w, 1); y += Look.P(14);
        var toggle = new Btn(share ? "\uE73E" : "", share ? Look.T("Sharing this computer", "שיתוף פעיל") : Look.T("Share this computer", "שיתוף המחשב הזה"), share ? Look.Green : Look.Plain,
            delegate { Ask("share", "share " + (share ? "off" : "on"), b => Look.T("Sharing: ", "השיתוף לא הופעל: ") + b); }).Fit();
        toggle.Enabled = !working && (on || share);
        Put(toggle, w - toggle.Width, y, toggle.Width, toggle.Height);
        Heading("\uE968", Look.T("My computers", "המחשבים שלי"), on ? "" : Look.T("Tailscale is off", "אין חיבור ל־Tailscale"), Look.Red, y + Look.P(2), w - toggle.Width - gap, 18);
        y += Look.P(52);
        foreach (object pc in L(Net, "computers")) {
            string name = S(pc, "name"), ip = S(pc, "ip"), os = S(pc, "os");
            bool online = B(pc, "online"), burrow = B(pc, "burrow");
            Heading(os == "macOS" ? "\uE7F8" : os == "windows" ? "\uE7F4" : "\uE977", name,
                !online ? Look.T("Off", "כבוי") : burrow ? Look.T("Connected", "מחובר") : B(pc, "silent") ? Look.T("No answer", "אין תשובה") : Look.T("Not sharing", "לא משתף"), !online ? Look.Slate : burrow ? Look.Green : Look.Amber, y, w, 16);
            y += Look.P(40);
            int n = 0;
            foreach (object p in L(pc, "profiles")) { Theirs(p, ip, name, (n % cols) * (cw + gap), y + (n / cols) * Look.P(78), cw); n++; }
            y += (n + cols - 1) / cols * Look.P(78) + Look.P(6);
        }
        return y;
    }
    void Theirs(object p, string ip, string computer, int x, int y, int w) {
        string id = S(p, "id"), title = S(p, "title"), state = S(p, "state"), key = ip + "/" + id, text; Color color;
        bool open = B(p, "open"), working = busy.Contains(key);
        StateChip(state, out text, out color);
        if (open) { text = Look.T("Open", "פתוח"); color = Look.Ocean; }
        if (working) { text = Look.T("Working", "בביצוע"); color = Look.Amber; }
        var c = Put(new Card(), x, y, w, Look.P(66));
        c.Draw = delegate(Graphics g, Card me) {
            me.Tile(g, S(p, "icon"), S(p, "color"), Look.P(14), Look.P(14), Look.P(38));
            int chip = me.Chip(g, text, color, Look.P(68), Look.P(21));
            using (var f = Look.F(16, true)) Look.Text(g, title, f, me.R(Look.P(64), 0, me.Width - Look.P(64 + 78) - chip, me.Height), Look.Ink, false);
        };
        var go = new Btn(open ? "\uE711" : "\uE8A7", "", open ? Look.Red : Look.Ocean, delegate {
            Ask(key, (open ? "close " : "open ") + id + " --on " + ip, b => Look.T(computer + ": ", "המחשב " + computer + " השיב: ") + b);
        }) { Enabled = !working && Store.ValidId(id) && (open || state == "ready" || state == "new"), AccessibleName = (open ? Look.T("Close", "סגירה") : Look.T("Open", "פתיחה")) + " " + title };
        go.Width = Look.P(44); c.Put(go, w - Look.P(12) - go.Width, Look.P(14));
    }

    // A picture of the window with made-up data, for the tests and the README.
    public void Shot(string file) {
        ShowInTaskbar = false; StartPosition = FormStartPosition.Manual; Location = new Point(-6000, -6000);
        Show(); Arrange(); Application.DoEvents();
        using (var b = new Bitmap(ClientSize.Width, ClientSize.Height)) {
            var full = new Bitmap(Width, Height);
            DrawToBitmap(full, new Rectangle(0, 0, Width, Height));
            var at = PointToScreen(Point.Empty);
            using (var g = Graphics.FromImage(b)) g.DrawImage(full, -(at.X - Left), -(at.Y - Top));
            b.Save(file);
        }
    }
}

// ---------------------------------------------------------------- start, and the tests
static class Program {
    static int bad;
    static StreamWriter report;
    static void Check(bool ok, string name) { report.WriteLine((ok ? "ok    " : "FAIL  ") + name); if (!ok) bad++; }
    static bool Throws(Action a) { try { a(); return false; } catch { return true; } }
    static bool Wait(int seconds, Func<bool> done) {
        for (int i = 0; i < seconds * 5; i++) { if (done()) return true; Application.DoEvents(); Thread.Sleep(200); }
        return done();
    }

    static void Unit(string root) {
        var s = new Store(root); s.Load();
        Check(!s.Damaged && s.Profiles.Count == 0 && s.IdleMinutes == 5, "no file = empty list");
        s.Profiles.Add(new Profile { Id = "work", Title = "עבודה \"א\"", StartUrl = "https://example.com/", Port = 9300 });
        s.Root["share"] = true; s.Root["future"] = "kept"; s.Save();
        var r = new Store(root); r.Load();
        Check(r.Profiles.Count == 1 && r.Profiles[0].Title == "עבודה \"א\"" && r.Profiles[0].Port == 9300 && r.Share, "saved list reads back");
        r.IdleMinutes = 30; r.Save(); s.Load();
        Check(s.IdleMinutes == 30 && (string)s.Root["future"] == "kept", "unknown settings are kept");
        Check(s.NewId("My Shop!") == "my-shop" && s.NewId("החנות") == "profile" && s.NewId("Work") == "work-2", "ids from names");
        Check(s.NewPort() == 9301, "next free port");
        Check(Store.CleanUrl("etsy.com") == "https://etsy.com/" && Store.CleanUrl("file:///c:/x") == "" && Store.CleanUrl("javascript:alert(1)") == "", "only web addresses");
        string chrome = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "Google\\Chrome");
        Check(Throws(delegate { s.FolderOf(new Profile { Id = "x", Folder = chrome.ToUpperInvariant() + "\\User Data" }); }), "everyday Chrome refused");
        Check(Throws(delegate { s.FolderOf(new Profile { Id = "..\\x" }); }) && Throws(delegate { s.FolderOf(new Profile { Id = "x", Folder = "C:\\" }); }), "bad id and whole drive refused");
        string f = s.FolderOf(s.Profiles[0]);
        Check(s.StateOf(s.Profiles[0]) == "new", "new profile"); Directory.CreateDirectory(f);
        Check(s.StateOf(s.Profiles[0]) == "ready", "ready profile");
        using (new FileStream(Path.Combine(f, "lockfile"), FileMode.Create, FileAccess.ReadWrite, FileShare.None)) Check(s.StateOf(s.Profiles[0]) == "in use", "held folder = in use");
        Check(!Session.Arguments(new Profile { Id = "a" }, f).Contains("remote-debugging"), "no port unless asked");
        Check(Session.Arguments(s.Profiles[0], f).Contains("--remote-debugging-port=9300 --remote-debugging-address=127.0.0.1"), "port on this computer only");
        var i = new Idle(5, 0);
        Check(i.Left(0) == 300 && i.Left(270000) == 30 && i.Left(400000) == 0, "idle countdown");
        i.Touch(280000); Check(i.Left(290000) == 290 && new Idle(0, 0).Left(long.MaxValue / 2) == -1, "activity and never close");
        File.WriteAllText(s.FilePath, "{broken"); s.Load();
        Check(s.Damaged && Throws(s.Save) && File.ReadAllText(s.FilePath) == "{broken", "damaged file is never overwritten");
    }
    static void Live(string root) {
        var s = new Store(root); s.Load();
        var p = new Profile { Id = "live", Title = "Live" };
        var one = new Session(s, p, Session.FindChrome(""));
        Check(Wait(60, delegate { return one.Up; }), "window is up and ours");
        Check(Throws(delegate { new Session(s, p, Session.FindChrome("")); }), "second open refused");
        one.Close();
        Check(Wait(30, delegate { return !one.Running; }), "closed without force");
        Check(Wait(10, delegate { return s.StateOf(p) == "ready"; }), "free again");
    }
    static void Demo(string root, string file) {
        var s = new Store(root); s.Load();
        s.Profiles.Add(new Profile { Id = "shop", Title = Look.T("Online shop", "חנות אונליין"), Group = Look.T("Business", "עסק"), Icon = "store", Color = "orange", StartUrl = "https://www.etsy.com", Port = 9300 });
        s.Profiles.Add(new Profile { Id = "mail", Title = Look.T("Support inbox", "שירות לקוחות"), Group = Look.T("Business", "עסק"), Icon = "mail", Color = "blue", StartUrl = "https://mail.google.com" });
        s.Profiles.Add(new Profile { Id = "video", Title = Look.T("Video channel", "ערוץ וידאו"), Group = Look.T("Creative", "יצירה"), Icon = "video", Color = "red", StartUrl = "https://studio.youtube.com", Port = 9301 });
        s.Profiles.Add(new Profile { Id = "design", Title = Look.T("Design", "עיצוב"), Group = Look.T("Creative", "יצירה"), Icon = "art", Color = "purple", StartUrl = "https://www.canva.com" });
        s.Save(); Directory.CreateDirectory(s.FolderOf(s.Profiles[0])); Directory.CreateDirectory(s.FolderOf(s.Profiles[2]));
        const string net = "{\"connected\":true,\"computers\":[{\"name\":\"studio-mac\",\"os\":\"macOS\",\"ip\":\"100.64.0.2\",\"online\":true,\"burrow\":true,\"profiles\":[{\"id\":\"research\",\"title\":\"@R\",\"icon\":\"search\",\"color\":\"green\",\"state\":\"in use\",\"open\":true},{\"id\":\"books\",\"title\":\"@B\",\"icon\":\"book\",\"color\":\"pink\",\"state\":\"ready\",\"open\":false}]}]}";
        using (var d = new Desk(s)) {
            d.Net = (Dictionary<string, object>)new JavaScriptSerializer().DeserializeObject(net.Replace("@R", Look.T("Research", "מחקר")).Replace("@B", Look.T("Bookkeeping", "הנהלת חשבונות")));
            d.ClientSize = new Size(Look.P(880), Look.P(820)); d.Shot(file);
        }
    }

    [STAThread] static int Main(string[] args) {
        Application.EnableVisualStyles(); Application.SetCompatibleTextRenderingDefault(false);
        if (args.Length == 1 && args[0] == "--share-service") {
            Process.Start(new ProcessStartInfo(Tool.FilePath, "serve") { UseShellExecute = false, CreateNoWindow = true });
            return 0;
        }
        if (args.Length == 2 && (args[0] == "--self-test" || args[0] == "--live-test" || args[0] == "--shot")) {
            string root = Path.Combine(Path.GetTempPath(), "burrow-test-" + Guid.NewGuid().ToString("N"));
            using (report = new StreamWriter(args[0] == "--shot" ? args[1] + ".txt" : args[1], false, new UTF8Encoding(false))) {
                try {
                    if (args[0] == "--self-test") Unit(root); else if (args[0] == "--live-test") Live(root); else Demo(root, args[1]);
                } catch (Exception e) { Check(false, e.ToString()); }
                report.WriteLine(bad == 0 ? "PASS" : bad + " FAILED");
            }
            try { Directory.Delete(root, true); } catch { }
            return bad == 0 ? 0 : 1;
        }
        bool first;
        using (new Mutex(true, "Local\\BurrowOlympus.Desk", out first)) {
            if (!first) return 0;
            var desk = new Desk(Store.Standard());
            desk.Start(args.Length == 2 && args[0] == "--open" ? args[1] : null);
            Application.Run(desk);
        }
        return 0;
    }
}
