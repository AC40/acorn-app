import SwiftUI

public struct AgentsAndKeysView: View {
    @Environment(AcornStore.self) private var store
    @State private var signingIn: AgentInfo?
    @State private var editingProvider: ProviderSlot?
    @State private var showAll = false
    @State private var query = ""

    public init() {}

    public var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            SettingsGroup(String(localized: "Agents"), footer: String(localized: "Run on the server using your subscriptions. Sign in once for all bots."), search: search) {
                let list = visibleAgents
                if list.isEmpty {
                    if store.agents.isEmpty { SkeletonRows(count: 3, avatar: true) }
                    else { Text("No agents match.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).groupRow(vertical: 12) }
                }
                ForEach(Array(list.enumerated()), id: \.element.id) { idx, agent in
                    if idx > 0 { RowDivider(inset: 52) }
                    AgentRow(agent: agent) { signingIn = agent }
                }
                if !showAll && typed.isEmpty && store.agents.count > list.count {
                    RowDivider(inset: 0)
                    Button { Motion.toggle(opening: true) { showAll = true } } label: {
                        Text("Show All \(store.agents.count) Agents").font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.accent)
                            .frame(maxWidth: .infinity).padding(10)
                    }
                    .buttonStyle(.acornRow)
                }
            }
            AgentUpdatesGroup()
            SettingsGroup(String(localized: "API keys"), footer: String(localized: "Pay-per-use providers. Keys stay on the server.")) {
                ForEach(Array(providers.enumerated()), id: \.element.id) { idx, slot in
                    if idx > 0 { RowDivider(inset: 52) }
                    ProviderRow(name: slot.name, kind: slot.kind, provider: slot.provider) { editingProvider = slot }
                }
                RowDivider(inset: 0)
                AddRow(String(localized: "Add Custom Endpoint")) {
                    editingProvider = ProviderSlot(id: "custom-\(Int(Date().timeIntervalSince1970))", name: String(localized: "Custom Endpoint"), kind: .openaiCompatible)
                }
            }
            TurnSettingsGroup()
            BotsWithOwn(what: .fallback)
            if store.maySetUp { PriceRefreshGroup() }
        }
        .loads {
            await store.refreshAgents()
            await store.loadTurnSettings()
            await store.loadAgentSettings()
        }
        .sheet(item: $signingIn) { agent in AgentSignInSheet(agent: agent) }
        .sheet(item: $editingProvider) { ProviderKeySheet(id: $0.id, kind: $0.kind, existing: $0.provider) }
    }

    private var typed: String { query.trimmingCharacters(in: .whitespaces) }

    private var search: GroupSearch? {
        store.agents.count > 12 ? GroupSearch(prompt: String(localized: "Search agents"), text: $query) : nil
    }

    private var visibleAgents: [AgentInfo] { Self.listed(store.agents, matching: typed, showAll: showAll) }

    static func listed(_ agents: [AgentInfo], matching typed: String, showAll: Bool) -> [AgentInfo] {
        let sorted = agents.sorted { ($0.ready ? 0 : $0.installed ? 1 : 2, $0.featured ? 0 : 1, $0.name) < ($1.ready ? 0 : $1.installed ? 1 : 2, $1.featured ? 0 : 1, $1.name) }
        if !typed.isEmpty {
            return sorted.filter { $0.name.localizedStandardContains(typed) || $0.description.localizedStandardContains(typed) }
        }
        return showAll ? sorted : sorted.filter { $0.featured || $0.installed }
    }

    private var providers: [ProviderSlot] {
        let builtIn: [(String, String, ProviderKind)] = [("anthropic", "Anthropic", .anthropic), ("openai", "OpenAI", .openai), ("openrouter", "OpenRouter", .openrouter), ("google", "Google", .google)]
        let own = store.providers.filter { p in !p.isVoice && !builtIn.contains { $0.0 == p.id } }
        return builtIn.map { id, name, kind in ProviderSlot(id: id, name: name, kind: kind, provider: store.providers.first { $0.id == id }) }
            + own.map { ProviderSlot(id: $0.id, name: $0.name, kind: $0.kind, provider: $0) }
    }
}

struct ProviderSlot: Identifiable {
    var id: String
    var name: String
    var kind: ProviderKind
    var provider: ProviderInfo?
}

struct AgentUpdatesBadge: View {
    @Environment(AcornStore.self) private var store
    var body: some View {
        let n = store.agentUpdates.count
        CountBadge(n, .quiet).accessibilityLabel(n == 1 ? "1 update available" : "\(n) updates available").accessibilityHidden(n == 0)
    }
}

struct AgentUpdatesGroup: View {
    @Environment(AcornStore.self) private var store
    @State private var checking = false
    @State private var error: AcornError?

    var body: some View {
        if let settings = store.agentSettings, store.agents.contains(where: \.installed) {
            let updates = store.agentUpdates, waiting = updates.filter { !$0.updating }
            VStack(alignment: .leading, spacing: 8) {
                SettingsGroup(String(localized: "Updates"), footer: String(localized: "New versions are verified before switching. Active bots finish on the previous version.")) {
                    SettingsRow(title: Self.title(updates), subtitle: updates.isEmpty ? nil : updates.map(\.name).joined(separator: ", ")) {
                        if checking || (waiting.isEmpty && !updates.isEmpty) {
                            ProgressView().controlSize(.small)
                        } else if updates.isEmpty {
                            Button("Check Now", action: check).buttonStyle(.acornSecondary(small: true)).fixedSize()
                                .accessibilityIdentifier("agents.check")
                        } else {
                            Button(waiting.count == 1 ? "Update" : "Update All", action: updateAll).buttonStyle(.acornPrimary(small: true)).fixedSize()
                                .accessibilityIdentifier("agents.updateAll")
                        }
                    }
                    RowDivider(inset: 12)
                    Toggle(isOn: Binding(get: { settings.autoUpdate }, set: { on in run { try await store.saveAgentSettings(.init(autoUpdate: on)) } })) {
                        VStack(alignment: .leading, spacing: 1) {
                            Text("Update agents automatically").font(.acornBody).foregroundStyle(AcornColor.ink)
                            Text("One day after release").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .toggleStyle(.switch).tint(AcornColor.moss)
                    .groupRow(vertical: 10)
                    .settingsMark(String(localized: "Update agents automatically"))
                    .spokenAsOneSwitch()
                    .accessibilityIdentifier("agents.autoUpdate")
                }
                if let error { ErrorMessageView(error) }
            }
            .animation(Motion.quick, value: updates.map(\.id))
        }
    }

    static func title(_ updates: [AgentInfo]) -> String {
        if updates.isEmpty { return String(localized: "All agents are up to date") }
        let running = updates.filter(\.updating).count
        if running == updates.count { return running == 1 ? String(localized: "Updating 1 agent…") : String(localized: "Updating \(running) agents…") }
        return updates.count == 1 ? String(localized: "1 update available") : String(localized: "\(updates.count) updates available")
    }

    private func check() {
        checking = true
        run { defer { checking = false }; try await store.checkAgentUpdates() }
    }

    private func updateAll() { run { try await store.updateAllAgents() } }

    private func run(_ work: @escaping () async throws -> Void) {
        error = nil
        Task { do { try await work() } catch { self.error = AcornError.from(error) } }
    }
}

struct AgentRow: View {
    var agent: AgentInfo
    var signIn: () -> Void
    @Environment(AcornStore.self) private var store
    @State private var error: AcornError?
    @State private var confirmRemove = false

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 12) {
                BrainSourceIcon(brain: .acp(agent.id), size: 30)
                VStack(alignment: .leading, spacing: 2) {
                    ViewThatFits(in: .horizontal) {
                        HStack(spacing: 6) { name.lineLimit(1); version }
                        VStack(alignment: .leading, spacing: 1) { name; version }
                    }
                    Text(status).font(.acornCaption).foregroundStyle(statusColor).lineLimit(1)
                }
                Spacer(minLength: 0)
                action.fixedSize()
            }
            if let error { ErrorMessageView(error) }
            else if let e = agent.updateError, !agent.updating {
                Text("Kept \(agent.installedVersion ?? String(localized: "previous version")). \(e)").font(.acornCaption).foregroundStyle(AcornColor.rust).lineLimit(3)
            } else if let e = agent.lastError { Text(e).font(.acornCaption).foregroundStyle(AcornColor.rust).lineLimit(2) }
        }
        .groupRow(vertical: 10)
    }

    private var name: some View { WrappingName(agent.name).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink) }
    @ViewBuilder private var version: some View {
        if !versionText.isEmpty { Text(versionText).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary).lineLimit(1).truncationMode(.middle) }
    }

    var versionText: String {
        guard agent.installed, let own = agent.installedVersion, !own.isEmpty else { return agent.version }
        return agent.updateAvailable ? "\(own) → \(agent.version)" : own
    }

    var status: String {
        if agent.installing { return String(localized: "Installing…") }
        if agent.updating { return String(localized: "Updating to \(agent.version)…") }
        if !agent.installed { return agent.description.isEmpty ? String(localized: "Not installed") : agent.description }
        if agent.ready { return agent.models.count == 1 ? String(localized: "Ready · 1 model") : String(localized: "Ready · \(agent.models.count) models") }
        if agent.auth == .required { return String(localized: "Sign in to use") }
        return String(localized: "Installed")
    }

    var statusColor: Color {
        if agent.ready { return AcornColor.moss }
        if agent.auth == .required && agent.installed { return AcornColor.amber }
        return AcornColor.inkSecondary
    }

    @ViewBuilder var action: some View {
        if agent.installing || agent.updating {
            ProgressView().controlSize(.small)
        } else if !agent.installed {
            Button("Install") {
                Task { do { try await store.installAgent(agent.id) } catch { self.error = AcornError.from(error) } }
            }
            .buttonStyle(.acornSecondary(small: true))
        } else {
            HStack(spacing: 8) {
                if agent.auth != .ok {
                    Button("Sign In…", action: signIn).buttonStyle(.acornPrimary(small: true))
                }
                if agent.updateAvailable {
                    Button("Update") {
                        error = nil
                        Task { do { try await store.updateAgent(agent.id) } catch { self.error = AcornError.from(error) } }
                    }
                    .buttonStyle(.acornSecondary(small: true))
                    .accessibilityLabel("Update \(agent.name)")
                    .accessibilityIdentifier("agents.update.\(agent.id)")
                }
                Menu {
                    if agent.auth == .ok {
                        Button("Sign In Again…", action: signIn)
                        Button("Sign Out") {
                            Task { do { try await store.api.logoutAgent(agent.id); await store.refreshAgents() } catch { self.error = AcornError.from(error) } }
                        }
                        Divider()
                    }
                    Button("Remove Agent…", systemImage: "trash", role: .destructive) { confirmRemove = true }
                } label: { Image(systemName: "ellipsis") }
                    .menuStyle(.button).buttonStyle(.acornIcon()).menuIndicator(.hidden).fixedSize().fingerMenu()
                    .accessibilityLabel("More for \(agent.name)")
            }
            .confirmationDialog("Remove \(agent.name)?", isPresented: $confirmRemove, titleVisibility: .visible) {
                Button("Remove", role: .destructive) {
                    Task { do { try await store.uninstallAgent(agent.id) } catch { self.error = AcornError.from(error) } }
                }
            } message: {
                Text("Removes its files from the server. You can reinstall anytime.")
            }
        }
    }
}

struct ProviderWords {
    struct Address {
        var title: String
        var example: String
    }

    var add = String(localized: "Add Key")
    var missing = String(localized: "No key (secret)", defaultValue: "No key")
    var remove = String(localized: "Remove Key…")
    var removeNow = String(localized: "Remove Key (secret)", defaultValue: "Remove Key")
    var afterRemoval = String(localized: "Bots cannot use its models until you add it again.")
    var broken = String(localized: "Key not working")
    var keyExample = "sk-…"
    var address: Address?
}

extension ProviderKind {
    var words: ProviderWords {
        switch self {
        case .anthropic, .openai, .openrouter, .google, .elevenlabs: ProviderWords()
        case .openaiCompatible, .anthropicCompatible:
            ProviderWords(remove: String(localized: "Remove Endpoint…"), removeNow: String(localized: "Remove Endpoint"),
                          address: .init(title: String(localized: "Base URL"), example: self == .anthropicCompatible ? "https://api.example.com" : "http://localhost:11434/v1"))
        case .voiceServer:
            ProviderWords(add: String(localized: "Add"), missing: String(localized: "No address"), remove: String(localized: "Remove Server…"),
                          removeNow: String(localized: "Remove Server"), afterRemoval: String(localized: "Calls cannot use it until you add it again."),
                          broken: String(localized: "Not working"), keyExample: String(localized: "Only if it asks for one"),
                          address: .init(title: String(localized: "Address"), example: "http://localhost:8000/v1"))
        }
    }
}

extension ProviderKind {
    var formatName: String {
        self == .anthropicCompatible ? String(localized: "Anthropic-compatible") : String(localized: "OpenAI-compatible")
    }
}

extension ProviderInfo {
    var status: String? {
        guard configured else { return nil }
        let saved = kind.isOwnEndpoint ? kind.formatName : (kind == .voiceServer ? baseUrl : keyHint) ?? String(localized: "Key saved")
        if isVoice { return saved + " · " + (lastError == nil ? String(localized: "Voice mode ready") : kind.words.broken) }
        if lastError != nil { return saved }
        return saved + " · " + (models.count == 1 ? String(localized: "1 model") : String(localized: "\(models.count) models"))
    }
}

struct ProviderRow: View {
    var name: String
    var kind: ProviderKind
    var provider: ProviderInfo?
    var edit: () -> Void
    @Environment(AcornStore.self) private var store
    @State private var confirmRemove = false
    @State private var error: AcornError?

    private var canRemove: Bool { provider.map { $0.configured || kind.isOwnEndpoint } ?? false }

    var body: some View {
        let words = kind.words
        Button(action: edit) {
            HStack(spacing: 12) {
                BrainSourceIcon(brain: .api(provider?.id ?? kind.rawValue), size: 30)
                VStack(alignment: .leading, spacing: 2) {
                    WrappingName(name).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink)
                    Text(provider?.status ?? words.missing).font(.acornCaption)
                        .foregroundStyle(provider?.configured != true ? AcornColor.inkTertiary : provider?.lastError == nil ? AcornColor.moss : AcornColor.inkSecondary)
                    if let e = provider?.lastError { Text(e).font(.acornCaption).foregroundStyle(AcornColor.rust).lineLimit(2) }
                }
                Spacer()
                Text(provider?.configured == true ? String(localized: "Change") : words.add).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.accent)
                if canRemove {
                    Menu {
                        Button(words.remove, systemImage: "trash", role: .destructive) { confirmRemove = true }
                    } label: { Image(systemName: "ellipsis") }
                        .menuStyle(.button).buttonStyle(.acornIcon()).menuIndicator(.hidden).fixedSize().fingerMenu()
                        .accessibilityLabel("More for \(name)")
                }
            }
            .groupRow(vertical: 10)
            .contentShape(Rectangle())
        }
        .buttonStyle(.acornRow)
        .contextMenu {
            if canRemove {
                Button(words.remove, systemImage: "trash", role: .destructive) { confirmRemove = true }
            }
        }
        .confirmationDialog(words.address != nil ? "Remove \(name)?" : "Remove the \(name) key?", isPresented: $confirmRemove, titleVisibility: .visible) {
            Button("Remove", role: .destructive) {
                guard let id = provider?.id else { return }
                Task { do { try await store.deleteProvider(id) } catch { self.error = AcornError.from(error) } }
            }
        } message: {
            Text(words.afterRemoval)
        }
        .overlay(alignment: .bottom) {
            if let error { ErrorMessageView(error).groupRow(vertical: 0).padding(.bottom, 4) }
        }
    }
}

struct ProviderKeySheet: View {
    var id: String
    var kind: ProviderKind
    var existing: ProviderInfo?
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var key = ""
    @State private var baseUrl = ""
    @State private var name = ""
    @State private var chosenFormat: ProviderKind?
    @State private var modelIds = ""
    @State private var tried: ProviderInfo?
    @State private var saving = false
    @State private var error: AcornError?

    private var format: ProviderKind { chosenFormat ?? kind }
    private var endpoint: ProviderInfo? { tried ?? existing }
    private var typesModels: Bool { format.isOwnEndpoint && (endpoint?.noModelList == true || endpoint?.typedModels.isEmpty == false) }
    private var isComplete: Bool {
        switch format {
        case .voiceServer: !baseUrl.isEmpty
        case .openaiCompatible, .anthropicCompatible: true
        case .anthropic, .openai, .openrouter, .google, .elevenlabs: !key.isEmpty || existing != nil
        }
    }

    var body: some View {
        let words = format.words
        SheetScaffold(existing?.name ?? (format.isOwnEndpoint ? String(localized: "Custom Endpoint") : BrainNames.prettify(id)),
                      size: CGSize(width: 480, height: words.address == nil ? 380 : format.isOwnEndpoint ? 620 : 520),
                      cancelTitle: tried == nil ? String(localized: "Cancel") : String(localized: "Close"),
                      confirm: SheetConfirm(String(localized: "Save"), disabled: saving || !isComplete, action: save)) {
            Form {
                if let address = words.address {
                    Section {
                        if format.isOwnEndpoint {
                            TextField("Name", text: $name, prompt: Text("Local Ollama"))
                            Picker("Format", selection: Binding(get: { format }, set: { chosenFormat = $0 })) {
                                ForEach(ProviderKind.ownEndpointFormats, id: \.self) { Text($0.formatName).tag($0) }
                            }
                        }
                        TextField(address.title, text: $baseUrl, prompt: Text(address.example))
                            .autocorrectionDisabled()
                            #if os(iOS)
                            .textInputAutocapitalization(.never).keyboardType(.URL)
                            #endif
                    }
                }
                Section {
                    SecureField("API key", text: $key, prompt: Text(endpoint?.keyHint.map { String(localized: "Leave empty to keep \($0)") } ?? words.keyExample))
                        .font(.acornMono)
                } footer: {
                    Text(help)
                }
                if let error { Section { ErrorMessageView(error) } }
                else if format.isOwnEndpoint, let problem = endpoint?.lastError {
                    Section { ErrorMessageView(AcornError(code: "endpoint_not_working", message: problem)) }
                }
                if typesModels {
                    Section {
                        MonoField(String(localized: "Models"), text: $modelIds, prompt: format == .anthropicCompatible ? "claude-sonnet-5-6" : "llama3.3", multiline: true)
                    } footer: {
                        Text("This endpoint has no list of its models. Type the model ids, one per line. Save tries the first one with a short message.")
                    }
                }
                if endpoint != nil {
                    Section {
                        Button(words.removeNow, role: .destructive) {
                            Task { do { try await store.deleteProvider(id); dismiss() } catch { self.error = AcornError.from(error) } }
                        }
                        .tint(AcornColor.rust)
                    }
                }
            }
            .formStyle(.grouped)
            .onAppear {
                name = existing?.name ?? ""
                baseUrl = existing?.baseUrl ?? ""
                modelIds = existing?.typedModels.joined(separator: "\n") ?? ""
            }
        }
    }

    var help: String {
        switch format {
        case .anthropic: return String(localized: "Create a key at console.anthropic.com.")
        case .openai: return String(localized: "Create a key at platform.openai.com.")
        case .openrouter: return String(localized: "Create a key at openrouter.ai/keys.")
        case .google: return String(localized: "Create a key at aistudio.google.com.")
        case .openaiCompatible: return String(localized: "Any server compatible with the OpenAI chat API.")
        case .anthropicCompatible: return String(localized: "Any server compatible with the Anthropic Messages API (/v1/messages), for example a gateway or a proxy. A key from Anthropic itself goes under Anthropic. A Claude subscription works through the Claude agent.")
        case .voiceServer: return String(localized: "Any OpenAI-compatible audio server (e.g., Speaches). Resolved from your Acorn server, so localhost refers to the server machine.")
        case .elevenlabs: return String(localized: "Create a key at elevenlabs.io › Developers › API keys. Used for meeting transcription and voice calls.")
        }
    }

    private var input: ProviderInput {
        var sent = ProviderInput(apiKey: key.isEmpty ? nil : key, baseUrl: baseUrl.isEmpty ? nil : baseUrl, name: name.isEmpty ? nil : name, enabled: true)
        if format.isOwnEndpoint {
            sent.kind = format
            if typesModels { sent.models = modelIds.split(whereSeparator: \.isNewline).map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty } }
        }
        return sent
    }

    func save() {
        saving = true
        error = nil
        Task {
            do {
                let now = try await store.saveProvider(id, input)
                key = ""
                if format.isOwnEndpoint, now.lastError != nil {
                    tried = now
                    Haptics.warning()
                } else {
                    Haptics.success()
                    dismiss()
                }
            } catch { self.error = AcornError.from(error) }
            saving = false
        }
    }
}

public struct AgentSignInSheet: View {
    public var agent: AgentInfo
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL
    @State private var signIn = AgentSignIn()
    @State private var input = ""
    @State private var showsTerminal = false
    @State private var showsOtherMethods = false

    public init(agent: AgentInfo) { self.agent = agent }

    private var flow: LoginFlow? { signIn.flowId.flatMap { store.loginFlows[$0] } }
    private var otherMethods: [AuthMethod] {
        let current = signIn.methodId ?? agent.authMethods.first?.id
        return agent.authMethods.filter { $0.id != current }
    }

    public var body: some View {
        SheetScaffold(String(localized: "Sign In"), size: CGSize(width: 540, height: 560),
                      cancelTitle: flow?.state == .succeeded ? String(localized: "Done") : String(localized: "Cancel")) {
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    HStack(spacing: 12) {
                        BrainSourceIcon(brain: .acp(agent.id), size: 40)
                        VStack(alignment: .leading, spacing: 2) {
                            Text("Sign in to \(agent.name)").font(.acornDisplay(22))
                            Text(stateText).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                        }
                    }
                    if let flow { flowBody(flow) }
                    if let error = signIn.error { ErrorMessageView(error) { start(signIn.methodId) } }
                    if !otherMethods.isEmpty && !signIn.isStarting && flow?.state != .succeeded { otherWays }
                }
                .padding(24)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .task {
            start(nil)
        }
        .task(id: signIn.flowId) {
            if let id = signIn.flowId { await store.followLogin(id) }
        }
        .onDisappear { Task { await signIn.close(store) } }
        .onChange(of: flow?.state) { _, state in
            if state == .succeeded {
                Haptics.success()
                Task { try? await Task.sleep(for: .seconds(1.2)); dismiss() }
            }
        }
    }

    private var otherWays: some View {
        DisclosureGroup(isExpanded: $showsOtherMethods) {
            VStack(spacing: 8) {
                ForEach(otherMethods) { m in
                    Button { start(m.id) } label: {
                        SettingsRow(icon: "person.badge.key", title: m.name, subtitle: m.description) { Image(systemName: "chevron.right").foregroundStyle(AcornColor.inkTertiary) }
                            .acornCard(padding: 0)
                    }
                    .buttonStyle(.acornRow)
                }
            }
            .padding(.top, 8)
        } label: {
            Text("Other ways to sign in").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
        }
    }

    private var stateText: String {
        switch flow?.state {
        case nil where signIn.error != nil: return String(localized: "Sign-in failed.")
        case nil: return String(localized: "Starting sign-in…")
        case .starting: return String(localized: "Starting…")
        case .waitingUser: return String(localized: "Complete sign-in in your browser.")
        case .verifying: return String(localized: "Checking…")
        case .succeeded: return String(localized: "You're signed in.")
        case .failed: return flow?.message ?? String(localized: "Sign-in failed.")
        case .cancelled: return String(localized: "Canceled.")
        }
    }

    @ViewBuilder
    func flowBody(_ flow: LoginFlow) -> some View {
        if flow.state == .succeeded {
            HStack(spacing: 10) {
                Image(systemName: "checkmark.seal.fill").font(.system(size: 28)).foregroundStyle(AcornColor.moss)
                Text("\(agent.name) is ready for your bots.").font(.acornBody.weight(.medium))
            }
            .padding(16).frame(maxWidth: .infinity, alignment: .leading)
            .background(AcornColor.moss.opacity(0.09), in: RoundedRectangle(cornerRadius: Radius.l, style: .continuous))
        }
        if let urlString = flow.url, let url = URL(string: urlString), !flow.state.isFinished {
            VStack(alignment: .leading, spacing: 8) {
                Text("1. Open sign-in page").acornSectionLabel()
                Button { openURL(url) } label: { Label("Open \(url.host() ?? "")", systemImage: "safari") }
                    .buttonStyle(.acornPrimary)
                Text(urlString).font(.acornMono).foregroundStyle(AcornColor.inkTertiary).lineLimit(2).textSelection(.enabled)
            }
        }
        if let code = flow.userCode, !flow.state.isFinished {
            VStack(alignment: .leading, spacing: 8) {
                Text("2. Enter this code").acornSectionLabel()
                HStack {
                    Text(code)
                        .font(.system(size: 34, weight: .semibold, design: .monospaced))
                        .tracking(4)
                        .lineLimit(1)
                        .minimumScaleFactor(0.5)
                        .foregroundStyle(AcornColor.ink)
                        .textSelection(.enabled)
                    Spacer()
                    CopyButton(text: code, title: String(localized: "Copy")).buttonStyle(.acornSecondary(small: true))
                }
                .padding(16)
                .acornSurface(stroke: AcornColor.accent.opacity(0.35), lineWidth: 1.5, dash: [6, 4])
            }
        }
        if flow.needsInput && !flow.state.isFinished {
            VStack(alignment: .leading, spacing: 8) {
                Text("Paste the code from the browser").acornSectionLabel()
                HStack {
                    TextField("Code", text: $input).textFieldStyle(.plain).font(.acornMono)
                        .padding(.horizontal, 10).padding(.vertical, 6)
                        .acornSurface(AcornColor.sunken, radius: Radius.s)
                        .autocorrectionDisabled()
                        #if os(iOS)
                        .textInputAutocapitalization(.never)
                        #endif
                        .onSubmit(sendInput)
                    Button("Continue", action: sendInput).buttonStyle(.acornPrimary(small: true)).disabled(input.isEmpty)
                }
            }
        }
        if flow.state == .waitingUser || flow.state == .verifying || flow.state == .starting {
            HStack(spacing: 8) {
                ProgressView().controlSize(.small)
                Text(flow.state == .verifying ? "Checking with \(agent.name)…" : "Waiting for sign-in…").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
            }
        }
        if flow.state == .failed {
            Button("Try Again") { start(signIn.methodId) }.buttonStyle(.acornPrimary(small: true))
        }
        if !flow.output.isEmpty {
            DisclosureGroup(isExpanded: $showsTerminal) {
                ScrollView {
                    Text(flow.output).font(.acornMono).foregroundStyle(AcornColor.inkSecondary).frame(maxWidth: .infinity, alignment: .leading).textSelection(.enabled)
                }
                .frame(maxHeight: 220)
                .padding(10)
                .background(AcornColor.sunken, in: RoundedRectangle(cornerRadius: Radius.m, style: .continuous))
                .defaultScrollAnchor(.bottom)
            } label: {
                Label("Terminal output", systemImage: "terminal").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
            }
        }
    }

    private func start(_ methodId: String?) {
        showsOtherMethods = false
        input = ""
        Task { await signIn.start(agent, method: methodId, store) }
    }

    private func sendInput() {
        guard let id = signIn.flowId, !input.isEmpty else { return }
        let text = input
        input = ""
        Task { do { try await store.api.sendLoginInput(id, text: text) } catch { signIn.error = AcornError.from(error) } }
    }
}

@Observable final class AgentSignIn {
    private(set) var flowId: String?
    private(set) var methodId: String?
    private(set) var isStarting = false
    var error: AcornError?
    private var isClosed = false

    func start(_ agent: AgentInfo, method: String?, _ store: AcornStore) async {
        guard !isStarting else { return }
        (methodId, error, isStarting) = (method, nil, true)
        await cancelRunning(store)
        flowId = nil
        do { flowId = try await store.startLogin(agentId: agent.id, methodId: method).id } catch { self.error = AcornError.from(error) }
        isStarting = false
        if isClosed { await close(store) }
    }

    func close(_ store: AcornStore) async {
        isClosed = true
        await cancelRunning(store)
    }

    private func cancelRunning(_ store: AcornStore) async {
        guard let flowId, store.loginFlows[flowId]?.state.isFinished == false else { return }
        try? await store.api.cancelLogin(flowId)
    }
}
