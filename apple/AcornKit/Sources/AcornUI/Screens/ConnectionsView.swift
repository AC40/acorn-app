import SwiftUI
import AuthenticationServices

extension ConnectionStatus {
    var color: Color {
        switch self {
        case .ok: return AcornColor.moss
        case .needsAuth: return AcornColor.amber
        case .error: return AcornColor.rust
        case .unknown: return AcornColor.amber
        }
    }
    var label: String {
        switch self {
        case .ok: return String(localized: "Connected")
        case .needsAuth: return String(localized: "Needs sign-in")
        case .error: return String(localized: "Error")
        case .unknown: return String(localized: "Not checked")
        }
    }
}

/// Settings › Connections: everything outside Acorn that bots can use, by what
/// it is: mail, the Apple apps, services (MCP servers), and the accounts whose
/// events start routines. One button adds any of them.
struct ConnectionsPage: View {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var sheet: ConnectionSheet?
    @State private var removing: Connection?
    @State private var error: AcornError?

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            Button { sheet = .gallery } label: { Label("Add a Connection", systemImage: "plus") }
                .buttonStyle(.acornPrimary(small: true))
                .accessibilityIdentifier("connections.add")
            if let error { ErrorMessageView(error) { Task { await load() } } }
            mail
            CalendarAccountsGroup { sheet = .calendars($0) }
            apple
            services
            EventAccountsGroup()
            MailOptionsGroup { sheet = .microsoft }
            AppleRecentGroup()
        }
        .task { await load() }
        .modifier(WatchesPermissions(host: store.appleHost))
        .onAppear(perform: takeRequest)
        .onChange(of: app.addsMailAccount, takeRequest)
        .onChange(of: app.addsConnection, takeRequest)
        .sheet(item: $sheet) { s in ConnectionSheetView(sheet: s) { sheet = $0 } }
    }

    private func load() async {
        async let access: Void = store.refreshAccess()
        do { try await store.refreshMail(); error = nil } catch {
            let e = AcornError.from(error)
            if e.code != "cancelled" { self.error = e }
        }
        await access
    }

    /// "Add Mail Account…" from the menu, or "Add a Connection" of a bot.
    private func takeRequest() {
        if app.addsMailAccount {
            app.addsMailAccount = false
            sheet = .mail(nil)
        } else if app.addsConnection {
            app.addsConnection = false
            sheet = .gallery
        }
    }

    @ViewBuilder private var mail: some View {
        let accounts = store.mail?.accounts ?? []
        SettingsGroup(String(localized: "Mail accounts"), footer: String(localized: "They work day and night on the server. Bots can search, read and sort, and write for you. Nothing is sent before you have seen it.")) {
            ForEach(accounts) { a in
                Button { sheet = .mail(a) } label: {
                    AccessRow(item: .mail(a.id), note: a.title == a.address ? nil : "\(a.address) · \(a.statusLine)")
                }
                .buttonStyle(.acornRow)
                RowDivider(inset: 54)
            }
            AddRow(String(localized: "Add Mail Account")) { sheet = .mail(nil) }
        }
        .animation(Motion.standard, value: accounts.map(\.id))
    }

    @ViewBuilder private var apple: some View {
        let kinds = AppleKind.allCases.filter { k in store.appleHost?.kinds.contains(k) == true || AccessGroup.apple.items(store).contains(.apple(k)) }
        if !kinds.isEmpty {
            SettingsGroup(String(localized: "Apple apps"), footer: String(localized: "The data stays on your device. A bot gets only what it asks for, and only while the device is awake and Acorn is open on it.")) {
                ForEach(Array(kinds.enumerated()), id: \.element) { i, kind in
                    if i > 0 { RowDivider(inset: 54) }
                    Button { sheet = .apple(AppleKindRequest(kind: kind)) } label: {
                        AccessRow(item: .apple(kind), note: note(kind))
                    }
                    .buttonStyle(.acornRow)
                    .accessibilityIdentifier("apple.\(kind.rawValue)")
                }
            }
        }
    }

    /// The Mail app and a mail account are two ways to the same mail.
    private func note(_ kind: AppleKind) -> String? {
        let off = store.state(of: .apple(kind)).level == .off
        if kind == .mail, off, store.mail?.accounts.isEmpty == false { return String(localized: "Off. You do not need it: the accounts above work without this Mac") }
        if kind == .calendar, off, store.calendarAccounts?.accounts.isEmpty == false { return String(localized: "Off. You do not need it for the calendars above") }
        return off ? String(localized: "Off") : nil
    }

    private var services: some View {
        SettingsGroup(String(localized: "Services"), footer: String(localized: "Tools from other services and your own servers (MCP). Sign-ins stay on the server.")) {
            ForEach(store.connections) { c in
                Button { sheet = .connection(c.id) } label: { AccessRow(item: .connection(c.id)) }.buttonStyle(.acornRow)
                    .contextMenu { Button("Remove Connection…", systemImage: "trash", role: .destructive) { removing = c } }
                    .confirmationDialog("Remove \(removing?.name ?? "")?", isPresented: $removing.holds(c),
                                        titleVisibility: .visible, presenting: removing) { c in
                        Button("Remove", role: .destructive) {
                            Task { do { try await store.deleteConnection(c.id); error = nil } catch { self.error = AcornError.from(error) } }
                        }
                    } message: { _ in
                        Text("Bots lose its tools. Its saved sign-in is deleted.")
                    }
                RowDivider(inset: 54)
            }
            AddRow(String(localized: "Add a Service")) { sheet = .gallery }
        }
    }
}

/// Looks at the Apple permissions again: the user may change one in the
/// system's settings while the page is open.
private struct WatchesPermissions: ViewModifier {
    var host: (any AppleDataHost)?
    #if os(iOS)
    @Environment(\.scenePhase) private var phase

    func body(content: Content) -> some View {
        content.onChange(of: phase, initial: true) { if phase == .active { host?.refresh() } }
    }
    #else
    // System Settings stands beside the window on the Mac, so the page has to
    // follow while Acorn is not the active app.
    func body(content: Content) -> some View {
        content.task {
            while !Task.isCancelled {
                host?.refresh()
                try? await Task.sleep(for: .seconds(2))
            }
        }
    }
    #endif
}

/// Every sheet of the page. One at a time: the gallery turns into the next.
enum ConnectionSheet: Identifiable {
    case gallery, custom, microsoft
    case template(ConnectionTemplate)
    case connection(String)
    case mail(MailAccount?)
    case calendars(CalendarAccount?)
    case apple(AppleKindRequest)
    case event(EventApp)

    var id: String {
        switch self {
        case .gallery: "gallery"
        case .custom: "custom"
        case .microsoft: "microsoft"
        case .template(let t): "template." + t.id
        case .connection(let id): "connection." + id
        case .mail(let a): "mail." + (a?.id ?? "")
        case .calendars(let a): "calendars." + (a?.id ?? "")
        case .apple(let r): "apple." + r.id
        case .event(let a): "event." + a.rawValue
        }
    }
}

private struct ConnectionSheetView: View {
    var sheet: ConnectionSheet
    var open: (ConnectionSheet) -> Void

    var body: some View {
        switch sheet {
        case .gallery: ConnectionGallery(open: open)
        case .custom: ConnectionEditor(.own())
        case .microsoft: MailMicrosoftSheet()
        case .template(let t): ConnectionEditor(.template(t))
        case .connection(let id): ConnectionDetail(connectionId: id)
        case .mail(let a): if let a { EditMailAccountSheet(account: a) } else { AddMailAccountSheet() }
        case .calendars(let a): CalendarAccountSheet(account: a)
        case .apple(let r): AppleTurnOnSheet(kind: r.kind, botId: r.botId)
        case .event(let a): if let account = a.account { EventAccountSheet(account) { _ in } }
        }
    }
}

/// All that can be connected, in one place, with a search field.
private struct ConnectionGallery: View {
    var open: (ConnectionSheet) -> Void
    @Environment(AcornStore.self) private var store
    @State private var query = ""

    private struct Tile: Identifiable {
        var id: String
        var title: String
        var text: String
        var icon: TileIcon
        var sheet: ConnectionSheet
    }

    var body: some View {
        SheetScaffold(String(localized: "Add a Connection"), size: CGSize(width: 660, height: 600)) {
            VStack(spacing: 0) {
                #if os(macOS)
                SearchField(String(localized: "Search"), text: $query).padding(.horizontal, 20).padding(.top, 16).padding(.bottom, 4)
                    .accessibilityIdentifier("gallery.search")
                #endif
                ScrollView {
                    VStack(alignment: .leading, spacing: 20) {
                        let groups = [(String(localized: "Your own data"), found(own)), (String(localized: "Services"), found(services))].filter { !$0.1.isEmpty }
                        ForEach(groups, id: \.0) { title, tiles in
                            VStack(alignment: .leading, spacing: 10) {
                                Text(title).acornSectionLabel().padding(.horizontal, PageMetrics.labelInset)
                                #if os(iOS)
                                VStack(spacing: 0) {
                                    ForEach(tiles) { t in
                                        if t.id != tiles.first?.id { RowDivider(inset: 54) }
                                        Button { open(t.sheet) } label: { row(t) }.buttonStyle(.acornRow)
                                            .accessibilityIdentifier("gallery.\(t.id)")
                                    }
                                }
                                .acornGroup()
                                #else
                                LazyVGrid(columns: [GridItem(.adaptive(minimum: textScaled(185)), spacing: 10, alignment: .top)], spacing: 10) {
                                    ForEach(tiles) { t in
                                        Button { open(t.sheet) } label: { ConnectionTile(icon: t.icon, title: t.title, text: t.text) }.buttonStyle(.acornTile(Radius.m))
                                            .accessibilityIdentifier("gallery.\(t.id)")
                                    }
                                }
                                #endif
                            }
                        }
                    }
                    .padding(PlatformTouch.isTouch ? 16 : 20)
                }
                #if os(iOS)
                .acornSearch($query, prompt: String(localized: "Search"))
                #endif
            }
        }
        .task { await store.refreshConnections() }
    }

    #if os(iOS)
    private func row(_ t: Tile) -> some View {
        HStack(spacing: Space.m) {
            t.icon.frame(width: 30)
            VStack(alignment: .leading, spacing: 2) {
                Text(t.title).font(.acornBody).foregroundStyle(AcornColor.ink)
                Text(t.text).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(2)
            }
            .multilineTextAlignment(.leading)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .groupRow(vertical: 10)
        .contentShape(Rectangle())
    }
    #endif

    private func found(_ tiles: [Tile]) -> [Tile] {
        let q = query.trimmingCharacters(in: .whitespaces)
        // "Your own server" stays: it is the way when nothing fits.
        return q.isEmpty ? tiles : tiles.filter { $0.id == "custom" || ($0.title + " " + $0.text).localizedCaseInsensitiveContains(q) }
    }

    private var own: [Tile] {
        var list = [Tile(id: "mail", title: String(localized: "Mail account"), text: String(localized: "iCloud, Gmail, Outlook or any other address. Works day and night."), icon: .symbol("envelope", AcornColor.sky), sheet: .mail(nil)),
                    Tile(id: "calendars", title: String(localized: "Calendar account"), text: String(localized: "iCloud, Fastmail, Nextcloud or another CalDAV server. Works day and night."), icon: .symbol("calendar", AcornColor.moss), sheet: .calendars(nil))]
        for kind in store.appleHost?.kinds ?? [] where store.appleHost?.report[kind].on == false {
            // Beside "Mail account", the Mail app would be the wrong choice for most.
            if kind == .mail { continue }
            let info = AppleKindInfo.of(kind)
            list.append(Tile(id: kind.rawValue, title: store.title(of: .apple(kind)), text: info.can.first ?? "", icon: .symbol(info.symbol, info.tint), sheet: .apple(AppleKindRequest(kind: kind))))
        }
        for kind in [EventApp.github, .linear] where store.eventCatalog?.accounts.contains(where: { $0.source == kind.rawValue }) != true {
            list.append(Tile(id: "event." + kind.rawValue, title: String(localized: "\(kind.addTitle) events"), text: String(localized: "A new issue or pull request can start a routine."),
                             icon: .service(name: kind.addTitle, address: nil), sheet: .event(kind)))
        }
        return list
    }

    private var services: [Tile] {
        store.catalog.filter { t in !store.connections.contains { t.matches($0) } }.map { t in
            Tile(id: t.id, title: t.name, text: t.description, icon: .service(name: t.name, address: t.input.address), sheet: .template(t))
        } + [Tile(id: "custom", title: String(localized: "Your own server"), text: String(localized: "Any MCP server: paste its URL, command or JSON config."), icon: .symbol("plus", AcornColor.accent), sheet: .custom)]
    }
}

/// The picture of a tile in the gallery.
private enum TileIcon: View {
    case symbol(String, Color)
    case service(name: String, address: String?)

    var body: some View {
        switch self {
        case .symbol(let name, let tint): SymbolTile(name, tint: tint, size: 32)
        case .service(let name, let address): ConnectionIcon(name: name, detail: address, size: 32)
        }
    }
}

/// The mark of a connection: the real logo of its service when Acorn knows
/// it, a symbol for a plain tool (mail, files, web), else the first letter.
struct ConnectionIcon: View {
    var name: String
    /// The address or the command line: it names the service more surely than the user's own name for it.
    var detail: String?
    var size: CGFloat

    init(name: String, detail: String? = nil, size: CGFloat) {
        self.name = name
        self.detail = detail
        self.size = size
    }

    init(_ connection: Connection, size: CGFloat) {
        self.init(name: connection.name, detail: connection.input.address, size: size)
    }

    init(_ template: ConnectionTemplate, size: CGFloat) {
        self.init(name: template.name, detail: template.input.address, size: size)
    }

    var body: some View {
        if let logo = BrandLogos.service(name: name, detail: detail) {
            LogoMark(logo: logo, size: size, lightTile: true)
        } else if let tool = BrandLogos.tool(name: name, detail: detail) {
            Image(systemName: tool.symbol)
                .font(.system(size: size * 0.46, weight: .semibold))
                .foregroundStyle(.white)
                .frame(width: textScaled(size), height: textScaled(size))
                .background(tool.tint.gradient, in: RoundedRectangle(cornerRadius: size * 0.26, style: .continuous))
        } else {
            // A hash that is the same on every launch and device (hashValue is
            // seeded per process, so the colour changed with every start).
            let hue = Double(name.unicodeScalars.reduce(UInt32(5381)) { ($0 &* 33) ^ $1.value } % 360) / 360
            Text(String(name.prefix(1)).uppercased())
                .font(.system(size: size * 0.45, weight: .bold, design: .rounded))
                .foregroundStyle(.white)
                .frame(width: textScaled(size), height: textScaled(size))
                .background(Color(hue: hue, saturation: 0.35, brightness: 0.62).gradient, in: RoundedRectangle(cornerRadius: size * 0.26, style: .continuous))
        }
    }
}

private struct ConnectionTile: View {
    var icon: TileIcon
    var title: String
    var text: String

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            icon
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink).lineLimit(1)
                Text(text).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                    // Two lines always, so that the tiles of a row are equally high.
                    .lineLimit(2, reservesSpace: true)
            }
            .multilineTextAlignment(.leading)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(10)
        .frame(maxWidth: .infinity, minHeight: 64, alignment: .topLeading)
        .acornSurface(radius: Radius.m)
        .contentShape(Rectangle())
    }
}

/// Status, tools, sign-in, test and delete for one connection.
struct ConnectionDetail: View {
    var connectionId: String
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @Environment(\.webAuthenticationSession) private var webAuth
    @State private var busy = false
    @State private var error: AcornError?
    @State private var editing = false
    @State private var confirmRemove = false

    var body: some View {
        let connection = store.connections.first(where: { $0.id == connectionId })
        SheetScaffold(String(localized: "Connection"), size: CGSize(width: 560, height: 640), cancelTitle: nil,
                      confirm: SheetConfirm(String(localized: "Done")) { dismiss() }) {
            if let c = connection {
                Form {
                    Section {
                        HStack(spacing: 12) {
                            ConnectionIcon(c, size: 40)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(c.name).font(.acornTitle)
                                Text(c.input.address)
                                    .font(.acornMono).foregroundStyle(AcornColor.inkSecondary).lineLimit(1).truncationMode(.middle)
                            }
                        }
                        LabeledContent("Status") {
                            HStack(spacing: 5) { Circle().fill(c.status.color).frame(width: 7, height: 7); Text(c.status.label) }
                        }
                        if let e = c.lastError { Text(e).font(.acornCaption).foregroundStyle(AcornColor.rust) }
                    }
                    Section {
                        if c.auth == .oauth || c.status == .needsAuth {
                            Button { signIn(c) } label: { Label(c.status == .needsAuth ? "Sign In…" : "Sign In Again…", systemImage: "person.badge.key") }
                        }
                        Button { test(c) } label: { Label("Test Connection", systemImage: "bolt.horizontal") }
                        Button { editing = true } label: { Label("Edit…", systemImage: "pencil") }
                        // Here, not under the tool list: with 60 tools it was
                        // far out of sight.
                        Button(role: .destructive) { confirmRemove = true } label: {
                            Label("Remove Connection…", systemImage: "trash").foregroundStyle(AcornColor.rust)
                        }
                    }
                    if let error { Section { ErrorMessageView(error) } }
                    // Before the tools: some services have 60 of them.
                    Section("Bots") { AccessToggles(item: .connection(c.id)) }
                    Section("Tools (\(c.tools.count))") {
                        if c.tools.isEmpty { Text("No tools yet. Test the connection to load them.").foregroundStyle(AcornColor.inkSecondary) }
                        ForEach(c.tools, id: \.name) { tool in
                            VStack(alignment: .leading, spacing: 2) {
                                HStack(spacing: 6) {
                                    Text(tool.name).font(.acornMono.weight(.medium))
                                    if tool.readOnly == true { Chip(String(localized: "read-only")) }
                                    if tool.destructive == true { Chip(String(localized: "destructive"), tint: AcornColor.rust) }
                                }
                                if !tool.description.isEmpty { Text(tool.description).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(3) }
                            }
                        }
                    }
                }
                .formStyle(.grouped)
                .confirmationDialog("Remove \(c.name)?", isPresented: $confirmRemove, titleVisibility: .visible) {
                    Button("Remove", role: .destructive) {
                        Task { do { try await store.deleteConnection(c.id); dismiss() } catch { self.error = AcornError.from(error) } }
                    }
                } message: {
                    Text("Bots lose its tools. Its saved sign-in is deleted.")
                }
                .disabled(busy)
                .sheet(isPresented: $editing) { ConnectionEditor(.edit(c)) }
            } else {
                ProgressView()
            }
        }
    }

    func test(_ c: Connection) {
        busy = true
        Task {
            do { try await store.testConnection(c.id); error = nil; Haptics.success() } catch { self.error = AcornError.from(error) }
            busy = false
        }
    }

    func signIn(_ c: Connection) {
        busy = true
        Task {
            do {
                try await ConnectionSignIn.run(c.id, store: store, webAuth: webAuth)
                Haptics.success()
                error = nil
            } catch let e as ASWebAuthenticationSessionError where e.code == .canceledLogin {
                // User closed the sheet.
            } catch {
                self.error = AcornError.from(error)
            }
            busy = false
        }
    }
}

/// The browser sign-in of a connection.
///
/// The app listens on its own `127.0.0.1` address and offers it to the
/// server. A server that is not reached over https uses it as the return
/// address (sign-in services refuse plain-http addresses that are not
/// local); the app then hands the answer to the server. A server with https
/// receives the answer itself. Both ways end on the `acorn://oauth-done`
/// link, which closes the sign-in sheet.
@MainActor
enum ConnectionSignIn {
    static func run(_ id: String, store: AcornStore, webAuth: WebAuthenticationSession) async throws {
        let api = store.api
        let done = DeepLink.oauthDone(connectionId: id).url
        let failure = SignInFailure()
        let receiver = try? await LoopbackReceiver.start { answer in
            do { try await api.finishOAuth(answer) } catch { failure.set(AcornError.from(error)) }
            return .redirect(done)
        }
        defer { receiver?.stop() }
        let start = try await api.startOAuth(connection: id, loopback: receiver?.redirectURL)
        guard let url = URL(string: start.url) else { throw AcornError(code: "bad_url", message: String(localized: "The server sent an invalid sign-in link.")) }
        _ = try await webAuth.authenticate(using: url, callbackURLScheme: "acorn", preferredBrowserSession: .shared)
        if let error = failure.value { throw error }
        try await store.testConnection(id)
    }
}

/// What the hand-over to the server failed with, set from the receiver's task.
private nonisolated final class SignInFailure: @unchecked Sendable {
    private let lock = NSLock()
    private var stored: AcornError?
    var value: AcornError? { lock.lock(); defer { lock.unlock() }; return stored }
    func set(_ error: AcornError) { lock.lock(); stored = error; lock.unlock() }
}

/// Choose which bots may use something new: all bots, or some. nil: all, also
/// the ones that come later. A thing that cannot be for all lists every bot instead.
struct BotAccessPicker: View {
    @Binding var botIds: [String]?
    var canBeForAll = true
    @Environment(AcornStore.self) private var store

    var body: some View {
        let all = store.bots.map(\.id), ids = botIds ?? all
        if canBeForAll {
            AllBotsToggle(chosen: ids, note: botIds == nil ? String(localized: "Also the bots you make later") : nil) { botIds = $0 ? nil : [] }
        } else if all.isEmpty {
            Text("You have no bots yet.").foregroundStyle(AcornColor.inkSecondary)
        } else if all.count > 1 {
            AllBotsToggle(chosen: ids) { botIds = $0 ? all : [] }
        }
        ForEach(store.bots) { bot in
            Toggle(isOn: Binding(get: { ids.contains(bot.id) }, set: { on in
                botIds = on ? ids + [bot.id] : ids.filter { $0 != bot.id }
            })) {
                HStack(spacing: 8) {
                    BlobView(avatar: bot.avatar, animated: false).frame(width: 20, height: 20)
                    Text(bot.name)
                }
            }
            .tint(AcornColor.moss)
        }
    }
}
