import SwiftUI

public enum BotSettingsSection: String, CaseIterable, Identifiable, Hashable, Sendable {
    case profile, brain, instructions, memory, chief, routines, connections, permissions, secrets, apple, computer
    public var id: String { rawValue }

    var title: String {
        switch self {
        case .profile: return "Profile"
        case .brain: return "Brain"
        case .instructions: return "Instructions"
        case .memory: return "Memory"
        case .chief: return "Chief of Staff"
        case .routines: return "Routines"
        case .connections: return "Connections"
        case .permissions: return "Permissions & Approvals"
        case .secrets: return "Secrets"
        case .apple: return "Apple Data"
        case .computer: return "Computer"
        }
    }

    var symbol: String {
        switch self {
        case .profile: return "person.crop.circle"
        case .brain: return "brain"
        case .instructions: return "text.quote"
        case .memory: return "books.vertical"
        case .chief: return "briefcase"
        case .routines: return "clock.arrow.circlepath"
        case .connections: return "puzzlepiece.extension"
        case .permissions: return "checkmark.shield"
        case .secrets: return "key"
        case .apple: return "calendar.badge.checkmark"
        case .computer: return "desktopcomputer"
        }
    }

    var tint: Color {
        switch self {
        case .profile: return AcornColor.accent
        case .brain: return AcornColor.plum
        case .instructions: return AcornColor.sky
        case .memory: return AcornColor.moss
        case .chief: return AcornColor.moss
        case .routines: return AcornColor.sky
        case .connections: return AcornColor.plum
        case .permissions: return AcornColor.amber
        case .secrets: return AcornColor.amber
        case .apple: return AcornColor.sky
        case .computer: return AcornColor.inkSecondary
        }
    }
}

/// All settings for one bot.
public struct BotSettingsView: View {
    var botId: String
    @State var section: BotSettingsSection
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    #if os(macOS)
    @Environment(\.macWindowSize) private var window
    #endif
    /// iPhone: the sections pushed on the list. A request for one section
    /// (Memory › All) opens on that section; Back leads to the list.
    @State private var path: [BotSettingsSection]
    @Environment(AppModel.self) private var app
    @State private var confirmDelete: Deletion?

    public init(botId: String, section: BotSettingsSection = .profile) {
        self.botId = botId
        _section = State(initialValue: section)
        _path = State(initialValue: section == .profile ? [] : [section])
    }

    public var body: some View {
        page
            .confirmsDelete($confirmDelete, onDelete: { dismiss() })
            .undoToasts()
    }

    /// At once, with an undo. A bot at work asks first.
    private func delete(_ bot: Bot) {
        if app.mustConfirm(.bot(bot)) { confirmDelete = .bot(bot); return }
        // No host: this sheet closes, so the main window shows the undo.
        Task { do { try await app.delete(.bot(bot)); dismiss() } catch { store.report(error) } }
    }

    @ViewBuilder private var page: some View {
        if let bot = store.bot(botId) {
            #if os(macOS)
            HStack(spacing: 0) {
                VStack(alignment: .leading, spacing: 0) {
                    HStack(spacing: 8) {
                        BlobView(avatar: bot.avatar, animated: false).frame(width: 28, height: 28)
                        Text(bot.name).font(.acornHeadline).foregroundStyle(AcornColor.ink)
                        Spacer()
                    }
                    .padding(.horizontal, 16).padding(.top, 18).padding(.bottom, 10)
                    List(BotSettingsSection.allCases, selection: Binding(get: { section }, set: { if let s = $0 { section = s } })) { s in
                        SidebarLabel(title: s.title, symbol: s.symbol, tint: s.tint, isSelected: s == section).sidebarText().tag(s)
                    }
                    .listStyle(.sidebar)
                    .scrollContentBackground(.hidden)
                    // About the whole bot, so it is not on one of the pages.
                    Button(role: .destructive) { delete(bot) } label: {
                        // Icon and name in line with the rows above.
                        HStack(spacing: 7) {
                            Image(systemName: "trash").frame(width: 20)
                            Text("Delete Bot")
                        }
                            .font(.acornCallout).foregroundStyle(AcornColor.rust)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .padding(.horizontal, 19).padding(.vertical, 14)
                    .accessibilityIdentifier("bot.delete")
                }
                .frame(width: min(textScaled(window.width < 900 ? 214 : 236), window.width * 0.36))
                .background(AcornColor.pane)
                Divider()
                VStack(spacing: 0) {
                    HStack {
                        Text(section.title).font(.acornTitle).foregroundStyle(AcornColor.ink)
                        Spacer()
                        Button("Done") { dismiss() }
                            .buttonStyle(.acornPrimary(small: true))
                            .keyboardShortcut(.defaultAction)
                    }
                    .padding(.horizontal, 24).padding(.vertical, 14)
                    Divider()
                    ScrollView {
                        BotSettingsSectionView(bot: bot, section: section).padding(24).frame(maxWidth: 640, alignment: .leading).frame(maxWidth: .infinity)
                    }
                }
                .background(AcornColor.canvas)
            }
            .macSheetFrame(width: 860, height: 640, minWidth: 600, minHeight: 420)
            #else
            NavigationStack(path: $path) {
                List {
                    Section {
                        HStack(spacing: 12) {
                            BlobView(avatar: bot.avatar).frame(width: 56, height: 56)
                            VStack(alignment: .leading) {
                                Text(bot.name).font(.acornDisplay(22))
                                Text("@\(bot.handle)").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                            }
                        }
                    }
                    .listRowBackground(AcornColor.surface)
                    Section {
                        ForEach(BotSettingsSection.allCases) { s in
                            NavigationLink(value: s) {
                                HStack(spacing: 12) {
                                    IconTile(symbol: s.symbol, tint: s.tint)
                                    Text(s.title).font(.acornBody).foregroundStyle(AcornColor.ink)
                                }
                                .padding(.vertical, 2)
                            }
                        }
                    }
                    .listRowBackground(AcornColor.surface)
                    Section {
                        Button("Delete Bot", role: .destructive) { delete(bot) }
                            .font(.acornBody).foregroundStyle(AcornColor.rust)
                            .accessibilityIdentifier("bot.delete")
                    }
                    .listRowBackground(AcornColor.surface)
                }
                .scrollContentBackground(.hidden)
                .background(AcornColor.canvas)
                .navigationDestination(for: BotSettingsSection.self) { s in
                    ScrollView { BotSettingsSectionView(bot: store.bot(botId) ?? bot, section: s).padding(16) }
                        .background(AcornColor.canvas)
                        .navigationTitle(s.title)
                        .navigationBarTitleDisplayMode(.inline)
                }
                .navigationTitle("Bot Settings")
                .navigationBarTitleDisplayMode(.inline)
                .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
            }
            #endif
        } else {
            EmptyStateView(symbol: "questionmark", title: "Bot not found", message: "It may have been deleted.")
        }
    }
}

struct BotSettingsSectionView: View {
    var bot: Bot
    var section: BotSettingsSection

    var body: some View {
        switch section {
        case .profile: BotProfileSection(bot: bot)
        case .brain: BotBrainSection(bot: bot)
        case .instructions: BotInstructionsSection(bot: bot)
        case .memory: MemoryListView(botId: bot.id)
        case .chief: BotChiefSection(bot: bot)
        case .routines: RoutinesView(botId: bot.id)
        case .connections: BotConnectionsSection(bot: bot)
        case .permissions: BotPermissionsSection(bot: bot)
        case .secrets: BotSecretsSection(bot: bot)
        case .apple: BotAppleSection(bot: bot)
        case .computer: BotComputerSection(bot: bot)
        }
    }
}

// MARK: - Sections

/// Name, role and avatar of a bot. Every change is saved by itself.
struct BotProfileSection: View {
    var bot: Bot
    @Environment(AcornStore.self) private var store
    @State private var draft: Profile
    /// What the server has, as far as this page knows.
    @State private var base: Profile
    @State private var saver = Autosaver()

    init(bot: Bot) {
        self.bot = bot
        _draft = State(initialValue: Profile(bot))
        _base = State(initialValue: Profile(bot))
    }

    struct Profile: Equatable {
        var name: String
        var role: String
        var avatar: Avatar

        init(_ bot: Bot) { (name, role, avatar) = (bot.name, bot.role, bot.avatar) }

        /// Only what differs from `old`. A bot keeps its name while the field is empty.
        func patch(from old: Profile) -> BotPatch? {
            let name = name.trimmed, role = role.trimmed
            let patch = BotPatch(name: name.isEmpty || name == old.name.trimmed ? nil : name,
                                 role: role == old.role.trimmed ? nil : role,
                                 avatar: avatar == old.avatar ? nil : avatar)
            return patch.name == nil && patch.role == nil && patch.avatar == nil ? nil : patch
        }

        /// Takes over what changed elsewhere, but not in a field with an edit.
        mutating func follow(_ now: Profile, from old: Profile) {
            name.follow(now.name, from: old.name)
            role.follow(now.role, from: old.role)
            if avatar == old.avatar { avatar = now.avatar }
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            BlobEditor(avatar: $draft.avatar).frame(maxWidth: .infinity)
            SettingsGroup("Name and role", footer: "Other bots reach this bot by its handle.") {
                LabeledField("Name") { TextField("Name", text: $draft.name, prompt: Text(base.name)).textFieldStyle(.plain).font(.acornBody) }
                RowDivider()
                LabeledField("Role") {
                    TextField("Role", text: $draft.role, prompt: Text("What is this bot for?"), axis: .vertical).textFieldStyle(.plain).font(.acornBody).lineLimit(1...3)
                }
                RowDivider()
                LabeledField("Handle") {
                    Text("@\(bot.handle)").font(.acornBody.monospaced()).foregroundStyle(AcornColor.inkSecondary).textSelection(.enabled)
                }
            }
            if let error = saver.error { ErrorMessageView(error) { save(closing: false) } }
            BotVoiceGroup(bot: bot)
            BotNotificationsGroup(bot: bot)
        }
        .autosaves(draft, save: save)
        .onChange(of: Profile(bot)) { _, now in
            // While saving, the answer brings the newest state.
            if !saver.isSaving { follow(now) }
        }
    }

    private func follow(_ now: Profile) {
        draft.follow(now, from: base)
        base = now
    }

    private func save(closing: Bool) {
        // A deleted bot has nothing to save.
        guard store.bot(bot.id) != nil, draft.patch(from: base) != nil else { return }
        let sent = draft
        saver.save(onError: closing ? { store.report($0) } : nil) {
            let old = base
            guard let patch = sent.patch(from: old) else { return }
            base = sent
            do {
                let now = Profile(try await store.updateBot(bot.id, patch))
                // The server may write a value in its own way; an edit made meanwhile stays.
                follow(now)
            } catch {
                base = old
                throw error
            }
        }
    }
}

struct BotBrainSection: View {
    var bot: Bot
    @Environment(AcornStore.self) private var store
    @State private var error: AcornError?

    var body: some View {
        VStack(alignment: .leading, spacing: 18) {
            HStack(spacing: 12) {
                BrainSourceIcon(brain: bot.brain, size: 40)
                VStack(alignment: .leading, spacing: 2) {
                    Text(store.sourceName(for: bot.brain)).font(.acornTitle)
                    Text(store.modelName(for: bot.brain) ?? "Default model").font(.acornBody).foregroundStyle(AcornColor.inkSecondary)
                }
            }
            Text("Change the brain any time, even mid-conversation. A different agent picks up from a summary of the thread, and you see first what it loses. Another model of the same agent just continues.")
                .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
            StandInNote(bot: bot)
            BrainPicker(current: bot.brain, botId: bot.id, embedded: true) { brain in
                Task { do { try await store.switchBrain(botId: bot.id, to: brain) } catch { self.error = AcornError.from(error) } }
            }
            .acornClipped()
            if let error { ErrorMessageView(error) }
            BotFallbackGroup(bot: bot)
        }
        .task { await store.refreshBrains() }
    }
}

struct BotConnectionsSection: View {
    var bot: Bot
    @Environment(AcornStore.self) private var store

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            Text("Which connections this bot may use.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
            SettingsGroup {
                if store.connections.isEmpty {
                    Text("No connections yet. Add them in Connections.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).padding(12)
                }
                ForEach(Array(store.connections.enumerated()), id: \.element.id) { idx, c in
                    if idx > 0 { RowDivider(inset: 52) }
                    HStack(spacing: 12) {
                        ConnectionIcon(c, size: 28)
                        VStack(alignment: .leading, spacing: 1) {
                            Text(c.name).font(.acornBody)
                            Text("\(c.tools.count) tools · \(c.status.label)").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                        }
                        Spacer()
                        Toggle(c.name, isOn: Binding(get: { bot.connectionIds.contains(c.id) }, set: { on in
                            let ids = on ? bot.connectionIds + [c.id] : bot.connectionIds.filter { $0 != c.id }
                            Task { do { try await store.updateBot(bot.id, BotPatch(connectionIds: ids)) } catch { store.report(error) } }
                        }))
                        .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                        .accessibilityLabel(c.name)
                    }
                    .padding(.horizontal, 12).padding(.vertical, 8)
                }
            }
            BotMailGroup(bot: bot)
        }
        .task { await store.refreshConnections() }
    }
}

struct BotSecretsSection: View {
    var bot: Bot
    @Environment(AcornStore.self) private var store

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            Text("Secrets this bot may use by name. It never sees the values.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
            SettingsGroup {
                Toggle(isOn: Binding(get: { bot.secretIds == nil }, set: { all in
                    Task { do { try await store.updateBot(bot.id, BotPatch(secretIds: .some(all ? nil : []))) } catch { store.report(error) } }
                })) { Text("All secrets").font(.acornBody).frame(maxWidth: .infinity, alignment: .leading) }
                    .toggleStyle(.switch).tint(AcornColor.moss)
                    .padding(12)
                if let ids = bot.secretIds {
                    ForEach(store.secrets) { s in
                        RowDivider()
                        Toggle(isOn: Binding(get: { ids.contains(s.id) }, set: { on in
                            let next = on ? ids + [s.id] : ids.filter { $0 != s.id }
                            Task { do { try await store.updateBot(bot.id, BotPatch(secretIds: .some(next))) } catch { store.report(error) } }
                        })) {
                            VStack(alignment: .leading, spacing: 1) {
                                Text(s.name).font(.acornMono)
                                if !s.label.isEmpty { Text(s.label).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary) }
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                        }
                        .toggleStyle(.switch).tint(AcornColor.moss)
                        .padding(.horizontal, 12).padding(.vertical, 8)
                    }
                }
            }
        }
        .task { await store.refreshSecrets() }
    }
}

struct BotPermissionsSection: View {
    var bot: Bot
    @Environment(AcornStore.self) private var store

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            VStack(alignment: .leading, spacing: 10) {
                Text("How often should \(bot.name) ask?").acornSectionLabel().padding(.horizontal, Space.xs)
                HStack(spacing: 10) {
                    ForEach(ApprovalPreset.allCases, id: \.self) { preset in
                        PresetCard(preset: preset, selected: bot.approvalPreset == preset) {
                            Task { do { try await store.updateBot(bot.id, BotPatch(approvalPreset: preset)) } catch { store.report(error) } }
                        }
                    }
                }
                // All three as high as the highest.
                .fixedSize(horizontal: false, vertical: true)
            }
            SettingsGroup("Abilities") {
                permissionToggle("Run commands", "terminal", \.shell, "Use a shell on its computer on the server.")
                RowDivider(inset: 52)
                permissionToggle("Use the internet", "globe", \.network, "Use web fetch tools. With Run commands on, the shell can still reach the network.")
                RowDivider(inset: 52)
                permissionToggle("Talk to other bots", "bubble.left.and.bubble.right", \.messageBots, "Send and answer messages between bots.")
                RowDivider(inset: 52)
                permissionToggle("Manage bots", "person.2.badge.gearshape", \.manageBots, "Create, change and delete other bots.")
                RowDivider(inset: 52)
                permissionToggle("Use your computer", "desktopcomputer", \.useComputer, "Control a Mac that allows it (always asks first).")
            }
            RulesEditor(botId: bot.id)
            DecisionsRow(botId: bot.id)
        }
    }

    func permissionToggle(_ title: String, _ icon: String, _ key: WritableKeyPath<BotPermissions, Bool>, _ detail: String) -> some View {
        SettingsRow(icon: icon, title: title, subtitle: detail) {
            Toggle(title, isOn: Binding(get: { bot.permissions[keyPath: key] }, set: { v in
                var p = bot.permissions
                p[keyPath: key] = v
                Task { do { try await store.updateBot(bot.id, BotPatch(permissions: p)) } catch { store.report(error) } }
            }))
            .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
            .accessibilityLabel(title)
        }
    }
}

struct PresetCard: View {
    var preset: ApprovalPreset
    var selected: Bool
    var action: () -> Void

    var body: some View {
        Button(action: action) {
            VStack(alignment: .leading, spacing: 6) {
                Image(systemName: icon).font(.system(size: 18)).foregroundStyle(selected ? AcornColor.accent : AcornColor.inkSecondary)
                // Three cards side by side: a word is made smaller, never broken.
                Text(title).font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink)
                    .lineLimit(1).minimumScaleFactor(0.6)
                Text(detail).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
            }
            .padding(12)
            .frame(maxWidth: .infinity, minHeight: 120, maxHeight: .infinity, alignment: .topLeading)
            .acornSurface(selected ? AcornColor.accentSoft : AcornColor.surface, stroke: selected ? AcornColor.accent : AcornColor.hairline, lineWidth: selected ? 1.5 : 1)
            .contentShape(Rectangle())
        }
        .buttonStyle(.acornTile(Radius.l))
        .accessibilityAddTraits(selected ? .isSelected : [])
    }

    var title: String {
        switch preset {
        case .autonomous: return "Autonomous"
        case .balanced: return "Balanced"
        case .careful: return "Careful"
        }
    }
    var icon: String {
        switch preset {
        case .autonomous: return "bolt.fill"
        case .balanced: return "scalemass"
        case .careful: return "hand.raised"
        }
    }
    var detail: String {
        switch preset {
        case .autonomous: return "Asks only for risky things like deleting or spending."
        case .balanced: return "Asks before changing things outside its computer."
        case .careful: return "Asks before every action with side effects."
        }
    }
}

/// Allow / deny / ask rules, global or for one bot.
public struct RulesEditor: View {
    var botId: String?
    @Environment(AcornStore.self) private var store
    @State private var editing: RuleEditRequest?

    public init(botId: String?) { self.botId = botId }

    struct RuleEditRequest: Identifiable {
        var rule: ApprovalRule?
        var id: String { rule?.id ?? "new" }
    }

    public var body: some View {
        let rules = store.rules.filter { botId == nil || $0.botId == nil || $0.botId == botId }
        SettingsGroup("Rules", footer: "Rules are checked before the preset. \"Always allow\" on an approval adds a rule here.") {
            if rules.isEmpty {
                Text("No rules yet.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).padding(12)
            }
            ForEach(Array(rules.enumerated()), id: \.element.id) { idx, rule in
                if idx > 0 { RowDivider(inset: 48) }
                Button { editing = RuleEditRequest(rule: rule) } label: { RuleRow(rule: rule, showsScope: botId == nil || rule.botId == nil) }
                    .buttonStyle(.acornRow)
            }
            RowDivider(inset: 0)
            AddRow("Add Rule") { editing = RuleEditRequest(rule: nil) }
        }
        .task { await store.loadRules() }
        .sheet(item: $editing) { req in RuleSheet(rule: req.rule, botId: req.rule?.botId ?? botId) }
    }
}

struct RuleRow: View {
    var rule: ApprovalRule
    var showsScope: Bool
    @Environment(AcornStore.self) private var store

    var body: some View {
        HStack(spacing: 12) {
            Text(rule.action.rawValue.capitalized)
                .font(.acornMicro)
                .foregroundStyle(color)
                .frame(width: textScaled(44))
                .padding(.vertical, 3)
                .background(color.opacity(0.12), in: Capsule())
            VStack(alignment: .leading, spacing: 2) {
                Text(rule.description.isEmpty ? humanMatch : rule.description).font(.acornCallout).foregroundStyle(AcornColor.ink).lineLimit(2)
                Text(details.joined(separator: " · "))
                    .font(.acornMicro).foregroundStyle(AcornColor.inkTertiary).lineLimit(1)
            }
            Spacer()
        }
        .padding(.horizontal, 12).padding(.vertical, 9)
        .contentShape(Rectangle())
    }

    var color: Color { rule.action == .allow ? AcornColor.moss : rule.action == .deny ? AcornColor.rust : AcornColor.amber }

    var details: [String] {
        var d: [String] = []
        if !rule.description.isEmpty { d.append(matchText) }
        if showsScope { d.append(rule.botId.flatMap { store.bot($0)?.name } ?? "All bots") }
        if rule.hits > 0 { d.append(rule.hits == 1 ? "used once" : "used \(rule.hits)×") }
        return d
    }

    /// A sentence for rules without a description.
    var humanMatch: String {
        let m = rule.match
        if let server = m.server { return "\(server) › \(m.tool ?? "any tool")" }
        if let kind = m.kind {
            if let pat = m.pattern { return "\(kind.capitalized) matching “\(ToolTitle.shortPath(pat))”" }
            return "Every \(kind) action"
        }
        if let tool = m.tool { return "Tool \(tool)" }
        return "Everything"
    }

    var matchText: String {
        var p: [String] = []
        if let k = rule.match.kind { p.append(k) }
        if let s = rule.match.server { p.append(s) }
        if let t = rule.match.tool { p.append(t) }
        if let pat = rule.match.pattern { p.append("“\(ToolTitle.shortPath(pat))”") }
        return p.isEmpty ? "everything" : p.joined(separator: " › ")
    }
}

struct RuleSheet: View {
    var rule: ApprovalRule?
    var botId: String?
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var scope: String?
    @State private var action: RuleAction = .allow
    @Environment(AppModel.self) private var app
    @Environment(\.undoHost) private var undoHost
    @State private var kind = ""
    @State private var server = ""
    @State private var tool = ""
    @State private var pattern = ""
    @State private var description = ""
    @State private var error: AcornError?

    var body: some View {
        SheetScaffold(rule == nil ? "New Rule" : "Edit Rule", size: CGSize(width: 500, height: rule == nil ? 500 : 560),
                      confirm: SheetConfirm("Save", action: save)) {
            Form {
                Section {
                    SegmentedChoice("Action", selection: $action, options: [.allow, .ask, .deny], showsTitle: true) { $0 == .allow ? "Allow" : $0 == .deny ? "Deny" : "Ask" }
                    PopUpPicker("Applies to", selection: $scope) {
                        Text("All bots").tag(String?.none)
                        ForEach(store.bots) { Text($0.name).tag(String?.some($0.id)) }
                    }
                }
                Section {
                    PopUpPicker("Kind", selection: $kind) {
                        Text("Any").tag("")
                        ForEach(["execute", "edit", "delete", "fetch", "mcp", "computer", "apple", "mail", "acorn"], id: \.self) { Text($0).tag($0) }
                    }
                    TextField("Connection", text: $server, prompt: Text("github (optional)"))
                    TextField("Tool", text: $tool, prompt: Text("create_* (glob, optional)")).font(.acornMono)
                    TextField("Pattern", text: $pattern, prompt: Text("git status* (glob over command, title or URL)")).font(.acornMono)
                } header: { Text("Match") } footer: {
                    if isExact { Text("This rule is for exactly this text: * and ? are ordinary characters. When you change the text, they stand for any text again.") }
                }
                Section { TextField("Description", text: $description, prompt: Text("Let bots read git status")) }
                if let error { Section { ErrorMessageView(error) } }
                if let rule {
                    Section {
                        Button("Delete Rule", role: .destructive) {
                            Task { do { try await app.delete(.rule(rule), host: undoHost); dismiss() } catch { self.error = AcornError.from(error) } }
                        }
                        .tint(AcornColor.rust)
                    }
                }
            }
            .formStyle(.grouped)
            .autocorrectionDisabled()
            .onAppear {
                scope = rule?.botId ?? botId
                if let r = rule {
                    action = r.action; kind = r.match.kind ?? ""; server = r.match.server ?? ""; tool = r.match.tool ?? ""
                    pattern = r.match.pattern ?? ""; description = r.description
                }
            }
        }
    }

    /// A rule made on a card is for exactly its text, until the text changes.
    var isExact: Bool { rule?.match.exact == true && pattern == rule?.match.pattern }

    func save() {
        func opt(_ s: String) -> String? { let t = s.trimmingCharacters(in: .whitespaces); return t.isEmpty ? nil : t }
        let input = ApprovalRuleInput(botId: scope, match: RuleMatch(kind: opt(kind), server: opt(server), tool: opt(tool), pattern: opt(pattern),
                                                                        // The same text stays exact; a new one is a pattern.
                                                                        exact: isExact ? true : nil),
                                      action: action, description: description)
        Task {
            do { try await store.saveRule(id: rule?.id, input); dismiss() } catch { self.error = AcornError.from(error) }
        }
    }
}

struct BotComputerSection: View {
    var bot: Bot
    @Environment(AcornStore.self) private var store

    var body: some View {
        VStack(alignment: .leading, spacing: 18) {
            HStack(alignment: .top, spacing: 12) {
                Image(systemName: "server.rack").font(.system(size: 20)).foregroundStyle(AcornColor.accent)
                VStack(alignment: .leading, spacing: 4) {
                    Text("Its own computer").font(.acornHeadline)
                    Text("\(bot.name) has a home folder on the server with a shell, files and the tools it installs. That's where it works, day and night.")
                        .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .acornCard()
            SettingsGroup("Your devices", footer: "A bot can only use a Mac that has \"Let bots use this Mac\" on, and only with the \"Use your computer\" permission. Every action goes through approvals.") {
                SettingsRow(icon: "desktopcomputer", title: "Use your computer", subtitle: bot.permissions.useComputer ? "Allowed" : "Not allowed") {
                    Toggle("Use your computer", isOn: Binding(get: { bot.permissions.useComputer }, set: { v in
                        var p = bot.permissions
                        p.useComputer = v
                        Task { do { try await store.updateBot(bot.id, BotPatch(permissions: p)) } catch { store.report(error) } }
                    }))
                    .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                }
                ForEach(store.devices.filter { $0.computer?.enabled == true }) { d in
                    RowDivider(inset: 52)
                    SettingsRow(icon: "laptopcomputer", iconTint: AcornColor.moss, title: d.name, subtitle: d.online ? "Online · offers its screen" : "Offline")
                }
            }
        }
        .task { await store.refreshDevices() }
    }
}

// MARK: - Memory

/// A bot's memories: search, add, pin, edit, forget.
public struct MemoryListView: View {
    var botId: String
    var limit: Int?
    @Environment(AcornStore.self) private var store
    @State private var memories: [Memory] = []
    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @Environment(\.undoHost) private var undoHost
    @State private var query = ""
    @State private var newText = ""
    @State private var loading = true
    @State private var error: AcornError?
    @State private var editing: Memory?
    /// Which memories are always in front of the bot. Nil with an older server.
    @State private var reach: MemoryReach?
    /// New in the last week. Empty with an older server.
    @State private var learned: [Learned] = []
    @State private var forgets = false

    public init(botId: String, limit: Int? = nil) {
        self.botId = botId
        self.limit = limit
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            if limit == nil {
                Text("What this bot remembers across conversations and brains. It saves memories itself; you can add, pin and forget them.")
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                if let reach, !reach.leftOut.isEmpty, let bot = store.bot(botId) {
                    MemoryReachCard(botName: bot.name, reach: reach, memories: memories, onPin: pin, onEdit: { editing = $0 }, onSearchOnly: searchOnly, onForget: delete) {
                        app.open(bot: bot.id)
                        app.composerTypeAhead = MemoryReachCard.request(reach.leftOut.count)
                        app.composerFocusToken += 1
                        app.botSettings = nil
                        dismiss()
                    }
                }
                if !learned.isEmpty, query.isEmpty, let bot = store.bot(botId) {
                    LearnedCard(botName: bot.name, learned: learned, onEdit: { editing = $0 }, onForget: delete)
                }
                SearchField("Search memories", text: $query)
                HStack {
                    TextField("Teach \(store.bot(botId)?.name ?? "it") something…", text: $newText).textFieldStyle(.plain).onSubmit(add)
                    Button("Add", action: add).buttonStyle(.acornPrimary(small: true)).disabled(newText.trimmingCharacters(in: .whitespaces).isEmpty)
                }
                .padding(9)
                .acornSurface(radius: Radius.m)
            }
            if let error { ErrorMessageView(error) }
            if loading && memories.isEmpty {
                SkeletonRows(count: 3, avatar: false)
            } else if memories.isEmpty {
                Text(query.isEmpty ? "No memories yet." : "Nothing matches.").font(.acornCallout).foregroundStyle(AcornColor.inkTertiary)
            } else {
                let shown = limit.map { Array(memories.prefix($0)) } ?? memories
                VStack(spacing: 0) {
                    ForEach(Array(shown.enumerated()), id: \.element.id) { idx, m in
                        if idx > 0 { RowDivider(inset: 34) }
                        MemoryRow(memory: m, compact: limit != nil, isLeftOut: reach?.leftOut.contains { $0.id == m.id } ?? false) { pin(m) } onEdit: { editing = m } onDelete: { delete(m) }
                    }
                }
                .acornSurface()
            }
            if limit == nil {
                Button("Forget Something…") { forgets = true }.buttonStyle(.acornSecondary(small: true, tint: AcornColor.rust))
                    .accessibilityHint("Takes words out of all that this bot reads")
            }
        }
        .task(id: botId + "\n" + query) {
            if memories.first.map({ $0.botId != nil && $0.botId != botId }) ?? false { memories = []; loading = true }
            if !query.isEmpty { try? await Task.sleep(for: .milliseconds(250)) }
            await load()
        }
        // The bot may have saved something during its turn.
        .onChange(of: store.bot(botId)?.status.state.isBusy) { _, busy in
            if busy == false { Task { await load() } }
        }
        // An undo brought one back.
        .onChange(of: store.memoriesTick) { Task { await load() } }
        .sheet(item: $editing) { m in MemoryEditSheet(memory: m) { updated in replace(updated) } }
        .sheet(isPresented: $forgets) { ForgetSheet(botId: botId, botName: store.bot(botId)?.name ?? "The bot") { Task { await load() } } }
    }

    func load() async {
        do {
            let list = try await store.api.memories(bot: botId, query: query)
            memories = list.sorted { ($0.pinned ? 0 : 1, $0.kind == .core ? 0 : 1, $1.updatedAt) < ($1.pinned ? 0 : 1, $1.kind == .core ? 0 : 1, $0.updatedAt) }
            error = nil
        } catch { self.error = AcornError.from(error) }
        loading = false
        await loadReach()
    }

    private func loadReach() async {
        guard limit == nil else { return }
        if let now = try? await store.api.memoryReach(bot: botId), now != reach { reach = now }
        if let now = try? await store.api.learned(bot: botId), now != learned { learned = now }
    }

    /// Stays in the memory, but is no longer meant to be there all the time.
    func searchOnly(_ m: Memory) {
        Task {
            do { replace(try await store.api.updateMemory(m.id, MemoryPatch(pinned: false, kind: .fact))) } catch { self.error = AcornError.from(error) }
        }
    }

    func add() {
        let text = newText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return }
        newText = ""
        Task {
            do { let m = try await store.api.addMemory(bot: botId, MemoryInput(content: text, kind: .fact)); memories.insert(m, at: 0); Haptics.success(); await loadReach() }
            catch { self.error = AcornError.from(error) }
        }
    }

    func pin(_ m: Memory) {
        Task {
            do { replace(try await store.api.updateMemory(m.id, MemoryPatch(pinned: !m.pinned))) } catch { self.error = AcornError.from(error) }
        }
    }

    func delete(_ m: Memory) {
        Task {
            do { try await app.delete(.memory(m), host: undoHost); memories.removeAll { $0.id == m.id }; await loadReach() } catch { self.error = AcornError.from(error) }
        }
    }

    func replace(_ m: Memory) {
        if let i = memories.firstIndex(where: { $0.id == m.id }) { memories[i] = m }
        Task { await loadReach() }
    }
}

struct MemoryRow: View {
    var memory: Memory
    var compact: Bool
    /// It should always be there but has no room.
    var isLeftOut = false
    var onPin: () -> Void
    var onEdit: () -> Void
    var onDelete: () -> Void

    /// How the bot comes to it.
    private var reach: String {
        guard memory.pinned || memory.kind == .core else { return memory.kind == .episode ? "What happened, found by search" : "Found by search" }
        return isLeftOut ? "No room, found by search" : memory.pinned ? "Pinned, always there" : "Key memory, always there"
    }

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: memory.pinned ? "pin.fill" : memory.kind == .core ? "star.fill" : memory.kind == .episode ? "calendar" : "circle.fill")
                .font(.system(size: memory.kind == .fact && !memory.pinned ? 5 : 10))
                .foregroundStyle(memory.pinned ? AcornColor.accent : memory.kind == .core ? AcornColor.amber : AcornColor.inkTertiary)
                .frame(width: textScaled(14), height: textScaled(16))
            VStack(alignment: .leading, spacing: 3) {
                Text(MarkdownCache.shared.attributed(memory.content)).font(.acornCallout).foregroundStyle(AcornColor.ink).lineLimit(compact ? 2 : nil).fixedSize(horizontal: false, vertical: true)
                if !compact {
                    Text("\(reach) · \(memory.savedBy("bot")) · \(memory.updatedAt.shortRelative)")
                        .font(.acornMicro).foregroundStyle(isLeftOut ? AcornColor.amber : AcornColor.inkSecondary)
                }
            }
            Spacer(minLength: 0)
        }
        .padding(.horizontal, 12).padding(.vertical, 9)
        .contentShape(Rectangle())
        .contextMenu {
            Button(memory.pinned ? "Unpin" : "Pin", systemImage: "pin", action: onPin)
            Button("Edit…", systemImage: "pencil", action: onEdit)
            Divider()
            Button("Forget", systemImage: "trash", role: .destructive, action: onDelete)
        }
        .swipeActions {
            Button("Forget", systemImage: "trash", role: .destructive, action: onDelete)
            Button(memory.pinned ? "Unpin" : "Pin", systemImage: "pin", action: onPin).tint(AcornColor.accent)
        }
    }
}

struct MemoryEditSheet: View {
    var memory: Memory
    var onSave: (Memory) -> Void
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var text = ""
    @State private var error: AcornError?

    var body: some View {
        SheetScaffold("Edit Memory", size: CGSize(width: 520, height: 400),
                      confirm: SheetConfirm("Save", disabled: text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty) {
            Task {
                do { onSave(try await store.api.updateMemory(memory.id, MemoryPatch(content: text))); dismiss() } catch { self.error = AcornError.from(error) }
            }
        }) {
            Form {
                FormTextArea("Memory", text: $text, lines: 3...10)
                Text(text.count == memory.content.count ? "\(text.count.formatted()) characters" : "\(text.count.formatted()) characters, before \(memory.content.count.formatted())")
                    .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                if let error { ErrorMessageView(error) }
            }
            .formStyle(.grouped)
            .onAppear { text = memory.content }
        }
    }
}
