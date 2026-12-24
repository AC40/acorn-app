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
        case .ok: return "Connected"
        case .needsAuth: return "Needs sign-in"
        case .error: return "Error"
        case .unknown: return "Not checked"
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
            apple
            services
            EventAccountsGroup()
            MailOptionsGroup { sheet = .microsoft }
            AppleRecentGroup()
        }
        .task {
            await load()
            // The user may change a permission in the system's settings and
            // come back: look again while this page is open.
            while !Task.isCancelled {
                store.appleHost?.refresh()
                try? await Task.sleep(for: .seconds(2))
            }
        }
        .onAppear(perform: takeRequest)
        .onChange(of: app.addsMailAccount, takeRequest)
        .onChange(of: app.addsConnection, takeRequest)
        .sheet(item: $sheet) { s in ConnectionSheetView(sheet: s) { sheet = $0 } }
        .confirmationDialog("Remove \(removing?.name ?? "")?", isPresented: Binding(get: { removing != nil }, set: { if !$0 { removing = nil } }),
                            titleVisibility: .visible, presenting: removing) { c in
            Button("Remove", role: .destructive) {
                Task { do { try await store.deleteConnection(c.id); error = nil } catch { self.error = AcornError.from(error) } }
            }
        } message: { _ in
            Text("Bots lose its tools. Its saved sign-in is deleted.")
        }
    }

    private func load() async {
        async let access: Void = store.refreshAccess()
        do { try await store.refreshMail(); error = nil } catch {
            let e = AcornError.from(error)
            if e.code != "cancelled", e.status != 404 { self.error = e }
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
        SettingsGroup("Mail accounts", footer: "They work day and night on the server. Bots can search, read and sort, and write for you. Nothing is sent before you have seen it.") {
            ForEach(accounts) { a in
                Button { sheet = .mail(a) } label: {
                    AccessRow(item: .mail(a.id), note: a.title == a.address ? nil : "\(a.address) · \(a.statusLine)")
                }
                .buttonStyle(.acornRow)
                RowDivider(inset: 54)
            }
            AddRow("Add Mail Account") { sheet = .mail(nil) }
        }
        .animation(Motion.gentle(Motion.standard), value: accounts.map(\.id))
    }

    @ViewBuilder private var apple: some View {
        let kinds = AppleKind.allCases.filter { k in store.appleHost?.kinds.contains(k) == true || AccessGroup.apple.items(store).contains(.apple(k)) }
        if !kinds.isEmpty {
            SettingsGroup("Apple apps", footer: "The data stays on your device. A bot gets only what it asks for, and only while the device is awake and Acorn is open on it.") {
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
        if kind == .mail, off, store.mail?.accounts.isEmpty == false { return "Off. You do not need it: the accounts above work without this Mac" }
        return off ? "Off" : nil
    }

    private var services: some View {
        SettingsGroup("Services", footer: "Tools from other services and your own servers (MCP). Sign-ins stay on the server.") {
            ForEach(store.connections) { c in
                Button { sheet = .connection(c.id) } label: { AccessRow(item: .connection(c.id)) }.buttonStyle(.acornRow)
                    .contextMenu { Button("Remove Connection…", systemImage: "trash", role: .destructive) { removing = c } }
                RowDivider(inset: 54)
            }
            AddRow("Add a Service") { sheet = .gallery }
        }
    }
}

/// Every sheet of the page. One at a time: the gallery turns into the next.
enum ConnectionSheet: Identifiable {
    case gallery, custom, microsoft
    case template(ConnectionTemplate)
    case connection(String)
    case mail(MailAccount?)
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
        case .custom: ConnectionEditor(template: nil, connection: nil)
        case .microsoft: MailMicrosoftSheet()
        case .template(let t): ConnectionEditor(template: t, connection: nil)
        case .connection(let id): ConnectionDetail(connectionId: id)
        case .mail(let a): MailAccountSheet(account: a)
        case .apple(let r): AppleTurnOnSheet(kind: r.kind, botId: r.botId)
        case .event(let a): EventAccountSheet(app: a) { _ in }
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
        var icon: AnyView
        var sheet: ConnectionSheet
    }

    var body: some View {
        SheetScaffold("Add a Connection", size: CGSize(width: 660, height: 600)) {
            VStack(spacing: 0) {
                SearchField("Search", text: $query).padding(.horizontal, 20).padding(.top, 16).padding(.bottom, 4)
                    .accessibilityIdentifier("gallery.search")
                ScrollView {
                    VStack(alignment: .leading, spacing: 20) {
                        let groups = [("Your own data", found(own)), ("Services", found(services))].filter { !$0.1.isEmpty }
                        ForEach(groups, id: \.0) { title, tiles in
                            VStack(alignment: .leading, spacing: 10) {
                                Text(title).acornSectionLabel().padding(.horizontal, Space.xs)
                                LazyVGrid(columns: [GridItem(.adaptive(minimum: textScaled(185)), spacing: 10, alignment: .top)], spacing: 10) {
                                    ForEach(tiles) { t in
                                        Button { open(t.sheet) } label: { ConnectionTile(icon: t.icon, title: t.title, text: t.text) }.buttonStyle(.acornTile(Radius.m))
                                            .accessibilityIdentifier("gallery.\(t.id)")
                                    }
                                }
                            }
                        }
                    }
                    .padding(20)
                }
            }
            .background(AcornColor.canvas)
        }
        .task { await store.refreshConnections() }
    }

    private func found(_ tiles: [Tile]) -> [Tile] {
        let q = query.trimmingCharacters(in: .whitespaces)
        // "Your own server" stays: it is the way when nothing fits.
        return q.isEmpty ? tiles : tiles.filter { $0.id == "custom" || ($0.title + " " + $0.text).localizedCaseInsensitiveContains(q) }
    }

    private var own: [Tile] {
        var list = [Tile(id: "mail", title: "Mail account", text: "iCloud, Gmail, Outlook or any other address. Works day and night.", icon: symbol("envelope", AcornColor.sky), sheet: .mail(nil))]
        for kind in store.appleHost?.kinds ?? [] where store.appleHost?.report[kind].on == false {
            // Beside "Mail account", the Mail app would be the wrong choice for most.
            if kind == .mail { continue }
            let info = AppleKindInfo.of(kind)
            list.append(Tile(id: kind.rawValue, title: store.title(of: .apple(kind)), text: info.can.first ?? "", icon: symbol(info.symbol, info.tint), sheet: .apple(AppleKindRequest(kind: kind))))
        }
        for kind in [EventApp.github, .linear] where store.eventCatalog?.accounts.contains(where: { $0.source == kind.rawValue }) != true {
            list.append(Tile(id: "event." + kind.rawValue, title: "\(kind.addTitle) events", text: "A new issue or pull request can start a routine.",
                             icon: AnyView(ConnectionIcon(name: kind.addTitle, size: 32)), sheet: .event(kind)))
        }
        return list
    }

    private var services: [Tile] {
        store.catalog.filter { t in !store.connections.contains { t.matches($0) } }.map { t in
            Tile(id: t.id, title: t.name, text: t.description, icon: AnyView(ConnectionIcon(t, size: 32)), sheet: .template(t))
        } + [Tile(id: "custom", title: "Your own server", text: "Any MCP server: paste its URL, command or JSON config.", icon: symbol("plus", AcornColor.accent), sheet: .custom)]
    }

    private func symbol(_ name: String, _ tint: Color) -> AnyView { AnyView(SymbolTile(name, tint: tint, size: 32)) }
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
        self.init(name: connection.name, detail: connection.url ?? ([connection.command ?? ""] + (connection.args ?? [])).joined(separator: " "), size: size)
    }

    init(_ template: ConnectionTemplate, size: CGFloat) {
        self.init(name: template.name, detail: template.input.url ?? ([template.input.command ?? ""] + (template.input.args ?? [])).joined(separator: " "), size: size)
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
    var icon: AnyView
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
        SheetScaffold("Connection", size: CGSize(width: 560, height: 640), cancelTitle: nil,
                      confirm: SheetConfirm("Done") { dismiss() }) {
            if let c = connection {
                Form {
                    Section {
                        HStack(spacing: 12) {
                            ConnectionIcon(c, size: 40)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(c.name).font(.acornTitle)
                                Text(c.transport == .http ? (c.url ?? "") : ([c.command ?? ""] + (c.args ?? [])).joined(separator: " "))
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
                                    if tool.readOnly == true { Chip("read-only") }
                                    if tool.destructive == true { Chip("destructive", tint: AcornColor.rust) }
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
                .sheet(isPresented: $editing) { ConnectionEditor(template: nil, connection: c) }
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
        guard let url = URL(string: start.url) else { throw AcornError(code: "bad_url", message: "The server sent an invalid sign-in link.") }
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
/// the ones that come later.
struct BotAccessPicker: View {
    @Binding var botIds: [String]?
    @Environment(AcornStore.self) private var store

    var body: some View {
        let ids = botIds ?? store.bots.map(\.id)
        AllBotsToggle(chosen: ids, note: botIds == nil ? "Also the bots you make later" : nil) { botIds = $0 ? nil : [] }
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

/// Add from the catalog, add a custom server, or edit one.
///
/// The sheet has two steps. First the form: for a custom server one field
/// takes whatever the server's instructions give (a URL, a command, a JSON
/// config) and fills the rest. Then the connection is saved, checked, and
/// signed in to when it asks for that, all in this sheet, so the user sees
/// "Connected" with the tools, or the reason it failed with a way to fix it.
struct ConnectionEditor: View {
    var template: ConnectionTemplate?
    var connection: Connection?
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @Environment(\.webAuthenticationSession) private var webAuth

    enum Phase: Equatable { case form, checking, signingIn, connected, failed }

    /// `pasted` opens the sheet with a text already in the paste field.
    init(template: ConnectionTemplate?, connection: Connection?, pasted: String = "") {
        self.template = template
        self.connection = connection
        _pasted = State(initialValue: pasted)
    }

    @State private var pasted: String
    @State private var name = ""
    @State private var transport: ConnectionTransport = .http
    @State private var url = ""
    @State private var command = ""
    @State private var args = ""
    @State private var headers: [NameValue] = []
    @State private var env: [NameValue] = []
    @State private var fieldValues: [String: String] = [:]
    @State private var botIds: [String]? = nil
    @State private var phase: Phase = .form
    /// The connection this sheet created: saving again updates it instead of adding a second one.
    @State private var savedId: String?
    @State private var error: AcornError?

    private var targetId: String? { savedId ?? connection?.id }
    private var saved: Connection? { targetId.flatMap { id in store.connections.first { $0.id == id } } }

    var body: some View {
        SheetScaffold(title, size: CGSize(width: 560, height: 620), cancelTitle: cancelTitle, confirm: confirm) {
            if phase == .form { form } else { progress }
        }
        .interactiveDismissDisabled(phase == .checking || phase == .signingIn)
    }

    private var title: String {
        if let connection { return "Edit \(connection.name)" }
        if let template { return "Add \(template.name)" }
        return "Add a Server"
    }

    private var cancelTitle: String? {
        switch phase {
        case .form: return "Cancel"
        case .checking, .signingIn, .connected: return nil
        case .failed: return "Close"
        }
    }

    private var confirm: SheetConfirm {
        switch phase {
        case .form: return SheetConfirm(connection == nil ? "Add" : "Save", disabled: !isValid, action: save)
        case .checking, .signingIn: return SheetConfirm("Connecting…", disabled: true) {}
        case .connected: return SheetConfirm("Done") { dismiss() }
        case .failed: return SheetConfirm(saved?.status == .needsAuth ? "Sign In…" : "Try Again", action: connect)
        }
    }

    // MARK: Step 1: the form

    private var form: some View {
        Form {
            if let template {
                Section {
                    HStack(spacing: 12) {
                        ConnectionIcon(template, size: 40)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(template.name).font(.acornTitle)
                            Text(template.description).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                        }
                    }
                    if let docs = template.docsUrl, let u = URL(string: docs) { Link("Documentation", destination: u).foregroundStyle(AcornColor.accent) }
                }
                if !template.inputNeeds.isEmpty {
                    Section {
                        ForEach(template.inputNeeds, id: \.id) { n in
                            TextField(n.label, text: binding("input:" + (n.id ?? "")), prompt: Text(n.label))
                                .autocorrectionDisabled()
                        }
                    } footer: {
                        Text(template.inputNeeds.map(\.description).filter { !$0.isEmpty }.joined(separator: " "))
                    }
                }
                if !template.secrets.isEmpty {
                    Section {
                        ForEach(template.secrets, id: \.self) { secretName in
                            if store.secrets.contains(where: { $0.name == secretName }) {
                                LabeledContent {
                                    Label("In your vault", systemImage: "checkmark.seal.fill").foregroundStyle(AcornColor.moss)
                                } label: {
                                    Text(secretName).font(.acornMono)
                                }
                            } else {
                                SecureField(secretName, text: binding(secretName), prompt: Text(need(secretName)?.label ?? "Paste the value"))
                            }
                        }
                    } footer: {
                        Text("Saved as secrets on the server. Bots never see the values.")
                    }
                }
                if template.auth == .oauth {
                    Section { Label("After you press Add, a browser window opens for you to sign in to \(template.name).", systemImage: "person.badge.key").foregroundStyle(AcornColor.inkSecondary) }
                }
            } else {
                if connection == nil {
                    Section {
                        TextField("Paste", text: $pasted, prompt: Text("https://mcp.example.com/mcp, npx -y some-mcp-server, or a JSON config"), axis: .vertical)
                            .labelsHidden()
                            .lineLimit(1...6)
                            .font(.acornMono)
                            .autocorrectionDisabled()
                            #if os(iOS)
                            .textInputAutocapitalization(.never)
                            #endif
                            .accessibilityIdentifier("connection.paste")
                            .onChange(of: pasted) { _, text in fill(from: text) }
                    } header: {
                        Text("Paste what the server's instructions give you")
                    } footer: {
                        pasteNote
                    }
                }
                Section {
                    TextField("Name", text: $name, prompt: Text(derivedName ?? "My server"))
                    SegmentedChoice("Type", selection: $transport, options: [ConnectionTransport.http, .stdio], showsTitle: true) { $0 == .stdio ? "Command on the server" : "Web address" }
                    if transport == .http {
                        TextField("URL", text: $url, prompt: Text("https://example.com/mcp"))
                            .autocorrectionDisabled()
                            #if os(iOS)
                            .textInputAutocapitalization(.never).keyboardType(.URL)
                            #endif
                    } else {
                        TextField("Command", text: $command, prompt: Text("npx"))
                            .autocorrectionDisabled()
                            .font(.acornMono)
                        TextField("Arguments", text: $args, prompt: Text("-y @playwright/mcp@latest"))
                            .autocorrectionDisabled()
                            .font(.acornMono)
                    }
                } footer: {
                    Text(transport == .http
                         ? "If the server asks for a sign-in, a browser window opens after you press \(connection == nil ? "Add" : "Save")."
                         : "The command runs on your Acorn server, not on this device.")
                }
                Section {
                    NameValueEditor(entries: transport == .http ? $headers : $env, namePrompt: transport == .http ? "Header" : "VARIABLE")
                } header: {
                    Text(transport == .http ? "Headers (for an API key)" : "Environment")
                } footer: {
                    Text("Pick a secret instead of typing a value to keep it out of sight.")
                }
            }
            Section("Bots") { BotAccessPicker(botIds: $botIds) }
            if let error { Section { ErrorMessageView(error) } }
        }
        .formStyle(.grouped)
        .task { await store.refreshSecrets() }
        .onAppear(perform: fill)
    }

    @ViewBuilder private var pasteNote: some View {
        if pasted.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            Text("A web address, a command, or the JSON block for Claude, Cursor or VS Code. Acorn fills in the fields below.")
        } else if let found = ConnectionPaste.parse(pasted) {
            Label(found.transport == .http ? "Read as a web address: \(found.name)" : "Read as a command: \(found.name)", systemImage: "checkmark.circle.fill")
                .foregroundStyle(AcornColor.moss)
        } else {
            Label("Acorn could not read this. Fill in the fields below.", systemImage: "questionmark.circle")
                .foregroundStyle(AcornColor.amber)
        }
    }

    /// The name used when the Name field is left empty.
    private var derivedName: String? {
        if transport == .http {
            return URL(string: url.trimmingCharacters(in: .whitespaces)).flatMap { $0.host() == nil ? nil : ConnectionPaste.name(forURL: $0) }
        }
        return command.isEmpty ? nil : ConnectionPaste.name(forCommand: command, args: ConnectionPaste.tokens(args))
    }

    private func fill(from text: String) {
        guard let found = ConnectionPaste.parse(text) else { return }
        name = found.name
        transport = found.transport
        url = found.url ?? ""
        command = found.command ?? ""
        args = Self.joined(found.args ?? [])
        headers = found.headers ?? []
        env = found.env ?? []
    }

    /// Arguments as one line that `ConnectionPaste.tokens` splits back into the same list.
    static func joined(_ args: [String]) -> String {
        args.map { arg in
            guard arg.isEmpty || arg.contains(where: { $0.isWhitespace || $0 == "\"" || $0 == "'" || $0 == "\\" }) else { return arg }
            return "\"" + arg.replacingOccurrences(of: "\\", with: "\\\\").replacingOccurrences(of: "\"", with: "\\\"") + "\""
        }.joined(separator: " ")
    }

    // MARK: Step 2: save, check, sign in

    private var progress: some View {
        let shownName = saved?.name ?? template?.name ?? name
        return ScrollView {
            VStack(spacing: 14) {
                if let saved { ConnectionIcon(saved, size: 56) } else if let template { ConnectionIcon(template, size: 56) } else { ConnectionIcon(name: shownName, size: 56) }
                Text(shownName).font(.acornTitle).foregroundStyle(AcornColor.ink)
                HStack(spacing: 8) {
                    switch phase {
                    case .checking, .signingIn, .form:
                        ProgressView().controlSize(.small)
                    case .connected:
                        Image(systemName: "checkmark.circle.fill").foregroundStyle(AcornColor.moss)
                    case .failed:
                        Image(systemName: saved?.status == .needsAuth ? "person.badge.key.fill" : "exclamationmark.triangle.fill")
                            .foregroundStyle(saved?.status == .needsAuth ? AcornColor.amber : AcornColor.rust)
                    }
                    Text(statusLine).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink)
                }
                .accessibilityElement(children: .combine)
                .accessibilityIdentifier("connection.progress")
                if phase == .signingIn {
                    Text("A browser window is open. Sign in there, then come back.")
                        .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.center)
                }
                if phase == .failed {
                    if let error {
                        ErrorMessageView(error).frame(maxWidth: 420)
                    } else if let text = saved?.lastError {
                        Text(text).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.center)
                            .frame(maxWidth: 420).textSelection(.enabled)
                    }
                    HStack(spacing: 10) {
                        Button("Change Settings") { phase = .form }.buttonStyle(.acornSecondary(small: true))
                        if savedId != nil {
                            Button("Remove", role: .destructive) { remove() }.buttonStyle(.acornSecondary(small: true))
                        }
                    }
                    Text("The connection is saved. You can also fix it later from the list.")
                        .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                }
                if phase == .connected, let tools = saved?.tools, !tools.isEmpty {
                    VStack(alignment: .leading, spacing: 8) {
                        Text("Your bots can now use").acornSectionLabel()
                        FlowLayout(spacing: 6) {
                            ForEach(tools.prefix(14), id: \.name) { Chip($0.name) }
                            if tools.count > 14 { Chip("+ \(tools.count - 14) more") }
                        }
                    }
                    .frame(maxWidth: 440, alignment: .leading)
                    .padding(.top, 6)
                }
            }
            .padding(.horizontal, 28).padding(.vertical, 36)
            .frame(maxWidth: .infinity)
        }
    }

    private var statusLine: String {
        switch phase {
        case .form, .checking: return "Checking the connection…"
        case .signingIn: return "Waiting for you to sign in…"
        case .connected:
            let n = saved?.tools.count ?? 0
            return n == 0 ? "Connected" : "Connected · \(n) tool\(n == 1 ? "" : "s")"
        case .failed: return saved?.status == .needsAuth ? "Not signed in yet" : "Could not connect"
        }
    }

    func need(_ secretName: String) -> TemplateNeed? {
        template?.needs?.first { $0.kind == "secret" && $0.id == secretName }
    }

    func binding(_ key: String) -> Binding<String> {
        Binding(get: { fieldValues[key] ?? "" }, set: { fieldValues[key] = $0 })
    }

    var isValid: Bool {
        if let template {
            let inputsOK = template.inputNeeds.allSatisfy { !(fieldValues["input:" + ($0.id ?? "")] ?? "").trimmingCharacters(in: .whitespaces).isEmpty }
            return inputsOK && template.secrets.allSatisfy { name in store.secrets.contains { $0.name == name } || !(fieldValues[name] ?? "").isEmpty }
        }
        if transport == .http {
            guard let u = URL(string: url.trimmingCharacters(in: .whitespaces)), let scheme = u.scheme?.lowercased() else { return false }
            return (scheme == "https" || scheme == "http") && u.host() != nil
        }
        return !command.trimmingCharacters(in: .whitespaces).isEmpty
    }

    func fill() {
        if connection == nil, name.isEmpty, url.isEmpty, command.isEmpty { fill(from: pasted) }
        guard let c = connection, savedId == nil, name.isEmpty else { return }
        name = c.name
        transport = c.transport
        url = c.url ?? ""
        command = c.command ?? ""
        args = Self.joined(c.args ?? [])
        headers = c.headers ?? []
        env = c.env ?? []
        botIds = c.botIds
    }

    private func input() -> ConnectionInput {
        if let template {
            var inputs: [String: String] = [:]
            for n in template.inputNeeds { if let id = n.id { inputs[id] = (fieldValues["input:" + id] ?? "").trimmingCharacters(in: .whitespaces) } }
            var input = template.filledInput(inputs)
            input.botIds = botIds
            return input
        }
        let typed = name.trimmingCharacters(in: .whitespaces)
        return ConnectionInput(name: typed.isEmpty ? (derivedName ?? "Server") : typed, transport: transport,
                               url: transport == .http ? url.trimmingCharacters(in: .whitespaces) : nil,
                               headers: transport == .http && !headers.isEmpty ? headers : nil,
                               command: transport == .stdio ? command.trimmingCharacters(in: .whitespaces) : nil,
                               args: transport == .stdio ? ConnectionPaste.tokens(args) : nil,
                               env: transport == .stdio && !env.isEmpty ? env : nil, botIds: botIds)
    }

    func save() {
        error = nil
        phase = .checking
        Task {
            do {
                if let template {
                    // New values become vault secrets; the template's input references them by name.
                    for secretName in template.secrets where !store.secrets.contains(where: { $0.name == secretName }) {
                        let value = fieldValues[secretName] ?? ""
                        try await store.saveSecret(id: nil, SecretInput(name: secretName, label: "\(template.name) · \(need(secretName)?.label ?? secretName)", value: value, botIds: nil))
                    }
                }
                let saved = try await store.saveConnection(id: targetId, input())
                if connection == nil { savedId = saved.id }
            } catch {
                // Nothing usable was saved: back to the form with the reason.
                self.error = AcornError.from(error)
                phase = .form
                return
            }
            await check()
        }
    }

    /// Try Again and Sign In on the result step.
    func connect() {
        error = nil
        phase = .checking
        Task { await check() }
    }

    private func check() async {
        guard let id = targetId else { phase = .form; return }
        do {
            try await store.testConnection(id)
            if saved?.status == .needsAuth {
                phase = .signingIn
                try await ConnectionSignIn.run(id, store: store, webAuth: webAuth)
            }
        } catch let e as ASWebAuthenticationSessionError where e.code == .canceledLogin {
            // The user closed the browser window: the result step offers Sign In again.
        } catch {
            self.error = AcornError.from(error)
        }
        if error == nil, saved?.status == .ok {
            phase = .connected
            Haptics.success()
        } else {
            phase = .failed
        }
    }

    private func remove() {
        guard let id = savedId else { return }
        Task {
            do { try await store.deleteConnection(id); dismiss() } catch { self.error = AcornError.from(error) }
        }
    }
}

/// Edits header or env entries; values can come from secrets.
struct NameValueEditor: View {
    @Binding var entries: [NameValue]
    var namePrompt: String
    @Environment(AcornStore.self) private var store

    var body: some View {
        ForEach(entries.indices, id: \.self) { i in
            HStack(spacing: 8) {
                // Two plain fields side by side; a form label on each would
                // push the text to the right edge and break the columns.
                TextField("Name", text: $entries[i].name, prompt: Text(namePrompt)).labelsHidden()
                    .textFieldStyle(.plain).multilineTextAlignment(.leading)
                    .font(.acornMono).frame(width: textScaled(190), alignment: .leading)
                Divider().frame(height: 16)
                if let ref = entries[i].secretRef {
                    Chip("secret: \(ref)", icon: "key.fill", isOn: true)
                    Spacer()
                } else {
                    TextField("Value", text: Binding(get: { entries[i].value ?? "" }, set: { entries[i].value = $0 }), prompt: Text("Value")).labelsHidden()
                        .textFieldStyle(.plain).multilineTextAlignment(.leading)
                        .font(.acornMono).frame(maxWidth: .infinity, alignment: .leading)
                }
                Menu {
                    Button("Plain Value") { entries[i].secretRef = nil }
                    if !store.secrets.isEmpty { Divider() }
                    ForEach(store.secrets) { s in Button(s.name) { entries[i].secretRef = s.name; entries[i].value = nil } }
                } label: { Image(systemName: "key").foregroundStyle(entries[i].secretRef == nil ? AcornColor.inkSecondary : AcornColor.accent) }
                    .menuStyle(.button).buttonStyle(.plain).menuIndicator(.hidden).fixedSize()
                    .help("Use a secret for this value")
                    .accessibilityLabel("Use a secret")
                Button { entries.remove(at: i) } label: { Image(systemName: "minus.circle.fill").foregroundStyle(AcornColor.rust) }
                    .buttonStyle(.plain)
                    .accessibilityLabel("Remove")
            }
        }
        Button { entries.append(NameValue(name: "")) } label: { Label("Add", systemImage: "plus") }
    }
}
