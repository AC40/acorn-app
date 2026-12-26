import SwiftUI

public enum BotSettingsSection: String, CaseIterable, Identifiable, Hashable, Sendable {
    case profile, brain, instructions, memory, access, permissions, routines, chief
    public var id: String { rawValue }

    /// The groups of the list: who it is, what it may do, what it does by itself.
    static let groups: [(title: String, sections: [BotSettingsSection])] = [
        (String(localized: "Who it is"), [.profile, .brain, .instructions, .memory]),
        (String(localized: "What it may do"), [.access, .permissions]),
        (String(localized: "What it does by itself"), [.routines, .chief]),
    ]

    var title: String {
        switch self {
        case .profile: String(localized: "Profile")
        case .brain: String(localized: "Brain")
        case .instructions: String(localized: "Instructions")
        case .memory: String(localized: "Memory")
        case .access: String(localized: "Access")
        case .permissions: String(localized: "Approvals")
        case .routines: String(localized: "Routines")
        case .chief: String(localized: "Chief of Staff")
        }
    }

    var symbol: String {
        switch self {
        case .profile: "person.crop.circle"
        case .brain: "brain"
        case .instructions: "text.quote"
        case .memory: "books.vertical"
        case .access: "person.badge.key"
        case .permissions: "checkmark.shield"
        case .routines: "clock.arrow.circlepath"
        case .chief: "briefcase"
        }
    }

    var tint: Color {
        switch self {
        case .profile: AcornColor.accent
        case .brain: AcornColor.plum
        case .instructions, .routines: AcornColor.sky
        case .memory, .access, .chief: AcornColor.moss
        case .permissions: AcornColor.amber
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
    @State private var confirmDelete: ChatEntry?

    public init(botId: String, section: BotSettingsSection = .profile) {
        self.botId = botId
        _section = State(initialValue: section)
        _path = State(initialValue: section == .profile ? [] : [section])
    }

    public var body: some View {
        page
            .needsEverything(String(localized: "Bot Settings"))
            #if os(macOS)
            .onChange(of: app.botSettings?.section) { _, asked in if let asked { section = asked } }
            .onChange(of: section) { app.botSettings?.section = section }
            #endif
            .undoToasts()
            .modifier(ErrorsOnTop())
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
                    List(selection: Binding(get: { section }, set: { if let s = $0 { section = s } })) {
                        ForEach(BotSettingsSection.groups, id: \.title) { group in
                            Section {
                                ForEach(group.sections.filter(store.shows)) { s in
                                    SidebarLabel(title: s.title, symbol: s.symbol, tint: s.tint, isSelected: s == section).sidebarText().tag(s)
                                        .accessibilityIdentifier("bot.page.\(s.rawValue)")
                                }
                            } header: {
                                Text(group.title).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
                            }
                        }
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
                    .confirmsDelete($confirmDelete, onDelete: { dismiss() })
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
                    BotSettingsPage {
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
                    ForEach(BotSettingsSection.groups, id: \.title) { group in
                        ListGroup(group.title) {
                            ForEach(group.sections.filter(store.shows)) { s in
                                ListPageRow(symbol: s.symbol, tint: s.tint, title: s.title, isOpen: path.last == s) { path.append(s) }
                            }
                        }
                    }
                    Section {
                        Button("Delete Bot", role: .destructive) { delete(bot) }
                            .font(.acornBody).foregroundStyle(AcornColor.rust)
                            .accessibilityIdentifier("bot.delete")
                            .confirmsDelete($confirmDelete, onDelete: { dismiss() })
                    }
                    .listRowBackground(AcornColor.surface)
                }
                .scrollContentBackground(.hidden)
                .background(AcornColor.page)
                .navigationDestination(for: BotSettingsSection.self) { s in
                    BotSettingsPage { BotSettingsSectionView(bot: store.bot(botId) ?? bot, section: s).padding(16) }
                        .background(AcornColor.page)
                        .navigationTitle(s.title)
                        .navigationBarTitleDisplayMode(.inline)
                }
                .navigationTitle("Bot Settings")
                .navigationBarTitleDisplayMode(.inline)
                .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
            }
            #endif
        } else {
            EmptyStateView(symbol: "questionmark", title: String(localized: "Bot not found"), message: String(localized: "It may have been deleted."))
        }
    }
}

/// A page of a bot's settings, with the row a search hit asked for.
private struct BotSettingsPage<Content: View>: View {
    @ViewBuilder var content: Content
    @Environment(AppModel.self) private var app
    @State private var spot: SettingsSpot?
    @State private var token = 0

    var body: some View {
        SettingsPageScroll(target: spot, token: token) { content }
            .onChange(of: app.botSettings?.spot, initial: true) { take() }
    }

    private func take() {
        guard let asked = app.botSettings?.spot else { return }
        app.botSettings?.spot = nil
        spot = asked
        token += 1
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
        case .routines: FeatureGate(page: .routines) { RoutinesView(botId: bot.id) }
        case .access: BotAccessSection(bot: bot)
        case .permissions: BotPermissionsSection(bot: bot)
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
            SettingsGroup(String(localized: "Name and role"), footer: String(localized: "Other bots reach this bot by its handle.")) {
                LabeledField(String(localized: "Name")) { TextField("Name", text: $draft.name, prompt: Text(base.name)).textFieldStyle(.plain).font(.acornBody) }
                RowDivider()
                LabeledField(String(localized: "Role")) {
                    TextField("Role", text: $draft.role, prompt: Text("What is this bot for?"), axis: .vertical).textFieldStyle(.plain).font(.acornBody).lineLimit(1...3)
                }
                RowDivider()
                LabeledField(String(localized: "Handle")) {
                    Text("@\(bot.handle)").font(.acornBody.monospaced()).foregroundStyle(AcornColor.inkSecondary).textSelection(.enabled)
                }
            }
            if let error = saver.error { ErrorMessageView(error) { save(closing: false) } }
            if store.has(.voice) { BotVoiceGroup(bot: bot) }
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
                    Text(store.modelName(for: bot.brain) ?? String(localized: "Default model")).font(.acornBody).foregroundStyle(AcornColor.inkSecondary)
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
            BotSpendingGroup(bot: bot)
        }
        .task { await store.refreshBrains() }
    }
}

struct BotPermissionsSection: View {
    var bot: Bot
    @Environment(AcornStore.self) private var store

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            VStack(alignment: .leading, spacing: 10) {
                Text("How often should \(bot.name) ask?").acornSectionLabel().padding(.horizontal, PageMetrics.labelInset)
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
            RulesEditor(botId: bot.id)
            DecisionsRow(botId: bot.id)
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
                Image(systemName: icon).font(.system(size: 18)).frame(height: 22).foregroundStyle(selected ? AcornColor.accent : AcornColor.inkSecondary)
                // Three cards side by side: a word is made smaller, never broken.
                Text(title).font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink)
                    .lineLimit(1).minimumScaleFactor(0.6)
                Text(detail).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
            }
            .groupRow(vertical: 12)
            .frame(maxWidth: .infinity, minHeight: 120, maxHeight: .infinity, alignment: .topLeading)
            .acornSurface(selected ? AcornColor.accentSoft : AcornColor.surface, stroke: selected ? AcornColor.accent : AcornColor.hairline, lineWidth: selected ? 1.5 : 1)
            .contentShape(Rectangle())
        }
        .buttonStyle(.acornTile(Radius.l))
        .accessibilityAddTraits(selected ? .isSelected : [])
    }

    var title: String { preset.title }
    var icon: String {
        switch preset {
        case .autonomous: return "bolt.fill"
        case .balanced: return "scalemass"
        case .careful: return "hand.raised"
        }
    }
    var detail: String {
        switch preset {
        case .autonomous: return String(localized: "Asks only for risky things like deleting or spending.")
        case .balanced: return String(localized: "Asks before changing things outside its computer.")
        case .careful: return String(localized: "Asks before every action with side effects.")
        }
    }
}
