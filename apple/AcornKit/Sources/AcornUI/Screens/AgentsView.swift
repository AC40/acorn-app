import SwiftUI

/// ACP agents (install, sign in) and API-key providers.
public struct AgentsAndKeysView: View {
    @Environment(AcornStore.self) private var store
    @State private var signingIn: AgentInfo?
    @State private var editingProvider: ProviderEditRequest?
    @State private var showAll = false
    @State private var query = ""

    public init() {}

    struct ProviderEditRequest: Identifiable {
        var id: String
        var kind: ProviderKind
        var existing: ProviderInfo?
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            SettingsGroup("Agents", footer: "Agents run on the server. Sign in once with your subscription and every bot can use it.") {
                let list = visibleAgents
                if list.isEmpty {
                    if store.agents.isEmpty { SkeletonRows(count: 3, avatar: true) }
                    else { Text("No agents match.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).padding(12) }
                }
                ForEach(Array(list.enumerated()), id: \.element.id) { idx, agent in
                    if idx > 0 { RowDivider(inset: 52) }
                    AgentRow(agent: agent) { signingIn = agent }
                }
                if !showAll && store.agents.count > visibleAgents.count {
                    RowDivider(inset: 0)
                    Button { Motion.toggle(opening: true) { showAll = true } } label: {
                        Text("Show All \(store.agents.count) Agents").font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.accent)
                            .frame(maxWidth: .infinity).padding(10)
                    }
                    .buttonStyle(.acornRow)
                }
            }
            AgentUpdatesGroup()
            if showAll {
                SearchField("Search agents", text: $query)
                    .transition(.reveal)
            }
            SettingsGroup("API keys", footer: "Or pay per use with a key. Keys stay on the server.") {
                ForEach(Array(providerRows.enumerated()), id: \.element.id) { idx, row in
                    if idx > 0 { RowDivider(inset: 52) }
                    ProviderRow(name: row.name, kind: row.kind, provider: row.provider) {
                        editingProvider = ProviderEditRequest(id: row.id, kind: row.kind, existing: row.provider)
                    }
                }
                RowDivider(inset: 0)
                AddRow("Add OpenAI-Compatible Endpoint") {
                    editingProvider = ProviderEditRequest(id: "custom-\(Int(Date().timeIntervalSince1970))", kind: .openaiCompatible, existing: nil)
                }
            }
            TurnSettingsGroup()
            BotsWithOwn(what: .fallback)
        }
        .task {
            await store.refreshAgents()
            await store.loadTurnSettings()
            await store.loadAgentSettings()
        }
        .sheet(item: $signingIn) { agent in AgentSignInSheet(agent: agent) }
        .sheet(item: $editingProvider) { req in ProviderKeySheet(id: req.id, kind: req.kind, existing: req.existing) }
    }

    var visibleAgents: [AgentInfo] {
        let sorted = store.agents.sorted { ($0.ready ? 0 : $0.installed ? 1 : 2, $0.featured ? 0 : 1, $0.name) < ($1.ready ? 0 : $1.installed ? 1 : 2, $1.featured ? 0 : 1, $1.name) }
        if showAll {
            let q = query.lowercased()
            return q.isEmpty ? sorted : sorted.filter { $0.name.lowercased().contains(q) || $0.description.lowercased().contains(q) }
        }
        return sorted.filter { $0.featured || $0.installed }
    }

    struct ProviderRowModel: Identifiable { var id: String; var name: String; var kind: ProviderKind; var provider: ProviderInfo? }

    var providerRows: [ProviderRowModel] {
        let builtIn: [(String, String, ProviderKind)] = [("anthropic", "Anthropic", .anthropic), ("openai", "OpenAI", .openai), ("openrouter", "OpenRouter", .openrouter), ("google", "Google", .google)]
        var rows = builtIn.map { id, name, kind in ProviderRowModel(id: id, name: name, kind: kind, provider: store.providers.first { $0.id == id }) }
        for p in store.providers where !builtIn.contains(where: { $0.0 == p.id }) && !p.isVoice {
            rows.append(ProviderRowModel(id: p.id, name: p.name, kind: p.kind, provider: p))
        }
        return rows
    }
}

/// How many agents have a newer version, on the row of the page.
struct AgentUpdatesBadge: View {
    @Environment(AcornStore.self) private var store
    var body: some View {
        let n = store.agentUpdates.count
        CountBadge(n, .quiet).accessibilityLabel(n == 1 ? "1 update available" : "\(n) updates available").accessibilityHidden(n == 0)
    }
}

/// New versions of the installed agents.
struct AgentUpdatesGroup: View {
    @Environment(AcornStore.self) private var store
    @State private var checking = false
    @State private var error: AcornError?

    var body: some View {
        if let settings = store.agentSettings, store.agents.contains(where: \.installed) {
            let updates = store.agentUpdates, waiting = updates.filter { !$0.updating }
            VStack(alignment: .leading, spacing: 8) {
                SettingsGroup("Updates", footer: "A new version is tried before bots get it. A bot that is working finishes on the old one.") {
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
                            Text("One day after a new version comes out").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .toggleStyle(.switch).tint(AcornColor.moss)
                    .padding(.horizontal, 12).padding(.vertical, 10)
                    .settingsMark("Update agents automatically")
                    .accessibilityIdentifier("agents.autoUpdate")
                }
                if let error { ErrorMessageView(error) }
            }
            .animation(Motion.quick, value: updates.map(\.id))
        }
    }

    static func title(_ updates: [AgentInfo]) -> String {
        if updates.isEmpty { return "All agents are up to date" }
        let running = updates.filter(\.updating).count
        if running == updates.count { return running == 1 ? "Updating 1 agent…" : "Updating \(running) agents…" }
        return updates.count == 1 ? "1 update available" : "\(updates.count) updates available"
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
                    // Beside the name when both fit on one line, else below it.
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
                Text("Still on \(agent.installedVersion ?? "the old version"). \(e)").font(.acornCaption).foregroundStyle(AcornColor.rust).lineLimit(3)
            } else if let e = agent.lastError { Text(e).font(.acornCaption).foregroundStyle(AcornColor.rust).lineLimit(2) }
        }
        .padding(.horizontal, 12).padding(.vertical, 10)
    }

    private var name: some View { Text(agent.name).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink) }
    @ViewBuilder private var version: some View {
        if !versionText.isEmpty { Text(versionText).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary).lineLimit(1).truncationMode(.middle) }
    }

    /// The version bots run on, and the newer one there is.
    var versionText: String {
        guard agent.installed, let own = agent.installedVersion, !own.isEmpty else { return agent.version }
        return agent.updateAvailable ? "\(own) → \(agent.version)" : own
    }

    var status: String {
        if agent.installing { return "Installing…" }
        if agent.updating { return "Updating to \(agent.version)…" }
        if !agent.installed { return agent.description.isEmpty ? "Not installed" : agent.description }
        if agent.ready { return "Ready · \(agent.models.count) model\(agent.models.count == 1 ? "" : "s")" }
        if agent.auth == .required { return "Sign in to use" }
        return "Installed"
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
                    .menuStyle(.button).buttonStyle(.acornIcon()).menuIndicator(.hidden).fixedSize()
                    .accessibilityLabel("More for \(agent.name)")
            }
            .confirmationDialog("Remove \(agent.name)?", isPresented: $confirmRemove, titleVisibility: .visible) {
                Button("Remove", role: .destructive) {
                    Task { do { try await store.uninstallAgent(agent.id) } catch { self.error = AcornError.from(error) } }
                }
            } message: {
                Text("Its files are deleted from the server. You can install it again later.")
            }
        }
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

    /// A custom endpoint goes away entirely; a built-in provider loses its key.
    private var removeTitle: String { kind == .openaiCompatible ? "Remove Endpoint…" : "Remove Key…" }

    var body: some View {
        Button(action: edit) {
            HStack(spacing: 12) {
                BrainSourceIcon(brain: .api(provider?.id ?? kind.rawValue), size: 30)
                VStack(alignment: .leading, spacing: 2) {
                    Text(name).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink)
                    if let p = provider, p.configured, p.lastError != nil, !p.isVoice {
                        Text(p.keyHint ?? "Key saved").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                    } else if let p = provider, p.configured {
                        Text("\(p.keyHint ?? "Key saved") · \(p.isVoice ? (p.lastError == nil ? "Voice mode ready" : "Key not working") : p.models.count == 1 ? "1 model" : "\(p.models.count) models")").font(.acornCaption).foregroundStyle(AcornColor.moss)
                    } else {
                        Text("No key").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                    }
                    if let e = provider?.lastError { Text(e).font(.acornCaption).foregroundStyle(AcornColor.rust).lineLimit(2) }
                }
                Spacer()
                Text(provider?.configured == true ? "Change" : "Add Key").font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.accent)
                if let p = provider, p.configured || kind == .openaiCompatible {
                    Menu {
                        Button(removeTitle, systemImage: "trash", role: .destructive) { confirmRemove = true }
                    } label: { Image(systemName: "ellipsis") }
                        .menuStyle(.button).buttonStyle(.acornIcon()).menuIndicator(.hidden).fixedSize()
                        .accessibilityLabel("More for \(p.name)")
                }
            }
            .padding(.horizontal, 12).padding(.vertical, 10)
            .contentShape(Rectangle())
        }
        .buttonStyle(.acornRow)
        .contextMenu {
            if let p = provider, p.configured || kind == .openaiCompatible {
                Button(removeTitle, systemImage: "trash", role: .destructive) { confirmRemove = true }
            }
        }
        .confirmationDialog(kind == .openaiCompatible ? "Remove \(name)?" : "Remove the \(name) key?", isPresented: $confirmRemove, titleVisibility: .visible) {
            Button("Remove", role: .destructive) {
                guard let id = provider?.id else { return }
                Task { do { try await store.deleteProvider(id) } catch { self.error = AcornError.from(error) } }
            }
        } message: {
            Text("Bots cannot use its models until you add it again.")
        }
        .overlay(alignment: .bottom) {
            if let error { ErrorMessageView(error).padding(.horizontal, 12).padding(.bottom, 4) }
        }
    }
}

/// Paste an API key (and base URL for compatible endpoints).
struct ProviderKeySheet: View {
    var id: String
    var kind: ProviderKind
    var existing: ProviderInfo?
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var key = ""
    @State private var baseUrl = ""
    @State private var name = ""
    @State private var saving = false
    @State private var error: AcornError?

    var body: some View {
        SheetScaffold(existing?.name ?? (kind == .openaiCompatible ? "Custom Endpoint" : BrainNames.prettify(id)),
                      size: CGSize(width: 480, height: kind == .openaiCompatible ? 520 : 380),
                      confirm: SheetConfirm("Save", disabled: saving || (key.isEmpty && existing == nil && kind != .openaiCompatible), action: save)) {
            Form {
                if kind == .openaiCompatible {
                    Section {
                        TextField("Name", text: $name, prompt: Text("Local Ollama"))
                        TextField("Base URL", text: $baseUrl, prompt: Text("http://localhost:11434/v1"))
                            .autocorrectionDisabled()
                            #if os(iOS)
                            .textInputAutocapitalization(.never).keyboardType(.URL)
                            #endif
                    }
                }
                Section {
                    SecureField("API key", text: $key, prompt: Text(existing?.keyHint.map { "Leave empty to keep \($0)" } ?? "sk-…"))
                        .font(.acornMono)
                } footer: {
                    Text(help)
                }
                if let error { Section { ErrorMessageView(error) } }
                if existing != nil {
                    Section {
                        Button(kind == .openaiCompatible ? "Remove Endpoint" : "Remove Key", role: .destructive) {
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
            }
        }
    }

    var help: String {
        switch kind {
        case .anthropic: return "Create a key at console.anthropic.com."
        case .openai: return "Create a key at platform.openai.com."
        case .openrouter: return "Create a key at openrouter.ai/keys."
        case .google: return "Create a key at aistudio.google.com."
        case .openaiCompatible: return "Any server that speaks the OpenAI chat API."
        case .elevenlabs: return "Create a key at elevenlabs.io › Developers › API keys. It writes down your meetings, and in voice mode it hears you and speaks."
        }
    }

    func save() {
        saving = true
        Task {
            do {
                try await store.saveProvider(id, ProviderInput(apiKey: key.isEmpty ? nil : key, baseUrl: baseUrl.isEmpty ? nil : baseUrl,
                                                               name: name.isEmpty ? nil : name, enabled: true))
                key = ""
                Haptics.success()
                dismiss()
            } catch { self.error = AcornError.from(error) }
            saving = false
        }
    }
}

/// Shows the server's login flow: open URL, device code, paste code, terminal.
public struct AgentSignInSheet: View {
    public var agent: AgentInfo
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL
    @State private var flowId: String?
    @State private var methodId: String?
    @State private var input = ""
    @State private var error: AcornError?
    @State private var showsTerminal = false
    @State private var copied = false

    public init(agent: AgentInfo) { self.agent = agent }

    var flow: LoginFlow? { flowId.flatMap { store.loginFlows[$0] } }

    public var body: some View {
        SheetScaffold("Sign In", size: CGSize(width: 540, height: 560),
                      cancelTitle: flow?.state == .succeeded ? "Done" : "Cancel", onCancel: close) {
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    HStack(spacing: 12) {
                        BrainSourceIcon(brain: .acp(agent.id), size: 40)
                        VStack(alignment: .leading, spacing: 2) {
                            Text("Sign in to \(agent.name)").font(.acornDisplay(22))
                            Text(stateText).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                        }
                    }
                    if flow == nil && agent.authMethods.count > 1 {
                        VStack(alignment: .leading, spacing: 8) {
                            Text("How do you want to sign in?").acornSectionLabel()
                            ForEach(agent.authMethods) { m in
                                Button { methodId = m.id; start() } label: {
                                    SettingsRow(icon: "person.badge.key", title: m.name, subtitle: m.description) { Image(systemName: "chevron.right").foregroundStyle(AcornColor.inkTertiary) }
                                        .acornCard(padding: 0)
                                }
                                .buttonStyle(.acornRow)
                            }
                        }
                    }
                    if let flow { flowBody(flow) }
                    if let error { ErrorMessageView(error) { start() } }
                }
                .padding(24)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .background(AcornColor.canvas)
        }
        .task {
            if agent.authMethods.count <= 1 { start() }
        }
        .task(id: flowId) {
            if let flowId { await store.followLogin(flowId) }
        }
        .onChange(of: flow?.state) { _, state in
            if state == .succeeded {
                Haptics.success()
                Task { try? await Task.sleep(for: .seconds(1.2)); dismiss() }
            }
        }
    }

    var stateText: String {
        switch flow?.state {
        case nil: return "Starting the sign-in on your server…"
        case .starting: return "Starting…"
        case .waitingUser: return "Finish the sign-in in your browser."
        case .verifying: return "Checking…"
        case .succeeded: return "You're signed in."
        case .failed: return flow?.message ?? "The sign-in didn't work."
        case .cancelled: return "Canceled."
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
                Text("1  Open the sign-in page").acornSectionLabel()
                Button { openURL(url) } label: { Label("Open \(url.host() ?? "page")", systemImage: "safari") }
                    .buttonStyle(.acornPrimary)
                Text(urlString).font(.acornMono).foregroundStyle(AcornColor.inkTertiary).lineLimit(2).textSelection(.enabled)
            }
        }
        if let code = flow.userCode, !flow.state.isFinished {
            VStack(alignment: .leading, spacing: 8) {
                Text("2  Enter this code").acornSectionLabel()
                HStack {
                    Text(code)
                        .font(.system(size: 34, weight: .semibold, design: .monospaced))
                        .tracking(4)
                        .lineLimit(1)
                        .minimumScaleFactor(0.5) // one line: a wrapped code is easy to mistype
                        .foregroundStyle(AcornColor.ink)
                        .textSelection(.enabled)
                    Spacer()
                    Button {
                        Clipboard.copy(code)
                        copied = true
                        Haptics.success()
                    } label: { Label(copied ? "Copied" : "Copy", systemImage: copied ? "checkmark" : "doc.on.doc") }
                        .buttonStyle(.acornSecondary(small: true))
                }
                .padding(16)
                .acornSurface(stroke: AcornColor.accent.opacity(0.35), lineWidth: 1.5, dash: [6, 4])
            }
        }
        if flow.needsInput && !flow.state.isFinished {
            VStack(alignment: .leading, spacing: 8) {
                Text(flow.inputPrompt ?? "Paste the code from the browser").acornSectionLabel()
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
                Text(flow.state == .verifying ? "Checking with \(agent.name)…" : "Waiting for you to finish…").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
            }
        }
        if flow.state == .failed {
            Button("Try Again") { start() }.buttonStyle(.acornPrimary(small: true))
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

    func start() {
        error = nil
        Task {
            do {
                let f = try await store.startLogin(agentId: agent.id, methodId: methodId)
                flowId = f.id
            } catch { self.error = AcornError.from(error) }
        }
    }

    func sendInput() {
        guard let id = flowId, !input.isEmpty else { return }
        let text = input
        input = ""
        Task { do { try await store.api.sendLoginInput(id, text: text) } catch { self.error = AcornError.from(error) } }
    }

    func close() {
        if let id = flowId, let f = flow, !f.state.isFinished {
            Task { try? await store.api.cancelLogin(id) }
        }
        dismiss()
    }
}
