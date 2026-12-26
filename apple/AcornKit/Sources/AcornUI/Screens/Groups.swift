import SwiftUI

// MARK: - Header pieces

/// The members as small faces, each a button that opens the bot's own thread.
struct MemberFaces: View {
    var group: BotGroup
    var size: CGFloat = 22
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app

    var body: some View {
        HStack(spacing: -size * 0.22) {
            ForEach(store.members(of: group)) { bot in
                let answering = group.status.botId == bot.id && group.status.state.isBusy
                Button { app.open(bot: bot.id) } label: {
                    BlobView(avatar: bot.avatar, mood: answering ? BlobMood(group.status.botStatus) : .idle)
                        .frame(width: size, height: size)
                        .background(Circle().fill(AcornColor.canvas).padding(-1.5))
                        .contentShape(Circle())
                }
                .buttonStyle(.plain)
                .help("Open \(bot.name)")
                .accessibilityLabel("Open \(bot.name)")
            }
        }
    }
}

enum GroupStatusText {
    /// "Ana is thinking · 1 queued"; nil while the group waits for you.
    static func text(_ group: BotGroup, store: AcornStore) -> String? {
        let s = group.status
        guard s.state != .idle || s.queueLength > 0 else { return nil }
        let who = store.bot(s.botId)?.name
        var text: String
        switch s.state {
        case .thinking: text = who.map { String(localized: "\($0) is thinking") } ?? String(localized: "Thinking")
        case .working: text = who.map { String(localized: "\($0) is working") } ?? String(localized: "Working")
        case .waitingApproval:
            if s.detail == BotStatus.asksDetail {
                text = who.map { String(localized: "\($0) needs your answer") } ?? String(localized: "Needs your answer")
            } else {
                text = who.map { String(localized: "\($0) needs your approval") } ?? String(localized: "Needs your approval")
            }
        case .error: text = s.detail ?? String(localized: "Something went wrong")
        default: text = s.state.label
        }
        if s.queueLength > 0 { text += " · " + String(localized: "\(s.queueLength) queued") }
        return text
    }
}

// MARK: - Inspector and page

/// What the side panel (Mac) or the group's page (iPhone) shows: the
/// members, how the group answers, and the way to change it.
public struct GroupInspector: View {
    public var group: BotGroup
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app

    public init(group: BotGroup) { self.group = group }

    public var body: some View {
        let members = store.members(of: group)
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                #if os(iOS)
                card
                #endif
                InspectorSection(String(localized: "Members"), action: store.setUp(String(localized: "Edit"), { app.editGroup = .init(groupId: group.id) })) {
                    ForEach(Array(members.enumerated()), id: \.element.id) { i, bot in
                        Button { app.open(bot: bot.id) } label: { memberRow(bot, lead: i == 0) }
                            .buttonStyle(.acornRow)
                            .help("Open \(bot.name)")
                    }
                }
                InspectorSection(String(localized: "How it answers")) {
                    Text(howItAnswers(lead: members.first))
                        .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .padding(16)
            #if os(iOS)
            .frame(maxWidth: 640)
            .frame(maxWidth: .infinity)
            .heroContent()
            #endif
        }
        #if os(iOS)
        .background(AcornColor.page)
        #endif
    }

    private func memberRow(_ bot: Bot, lead: Bool) -> some View {
        HStack(spacing: 10) {
            BotAvatar(bot: bot, size: 30, showsStatus: true)
            VStack(alignment: .leading, spacing: 1) {
                HStack(spacing: 6) {
                    Text(bot.name).font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink).lineLimit(1)
                    if lead {
                        Text("Leads").font(.acornMicro.weight(.semibold)).foregroundStyle(AcornColor.accent)
                            .padding(.horizontal, 6).padding(.vertical, 1)
                            .background(AcornColor.accentSoft, in: Capsule())
                    }
                }
                Text(bot.role.isEmpty ? "@" + bot.handle : bot.role)
                    .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
            }
            Spacer(minLength: 4)
            RowChevron()
        }
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
        .accessibilityHint("Opens the bot's own chat")
    }

    private func howItAnswers(lead: Bot?) -> String {
        let n = min(group.maxAnswers, group.memberIds.count)
        let lead = lead?.name ?? String(localized: "The first member")
        return String(localized: "\(lead) answers first and asks others when they can help. Up to \(n) bots answer a message. Type @ to ask someone directly, or @everyone to ask all.")
    }

    #if os(iOS)
    private var card: some View {
        VStack(spacing: 10) {
            GroupAvatar(group: group, size: 104)
            Text(group.name).font(.acornDisplay(26)).multilineTextAlignment(.center).heroName()
            if let status = GroupStatusText.text(group, store: store) {
                Text(status).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            } else {
                Text("\(group.memberIds.count) bots").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            }
            if store.maySetUp {
                Button { app.editGroup = .init(groupId: group.id) } label: { Label("Edit", systemImage: "pencil") }
                    .buttonStyle(.acornSecondary(small: true))
                    .padding(.top, 4)
            }
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 8)
    }
    #endif
}

// MARK: - New and edit

/// Makes a group, or changes one: its name, its members (the first leads)
/// and how many may answer a message. Changes to an existing group are saved
/// by themselves. It can also be deleted here; its bots stay.
public struct GroupEditor: View {
    /// nil: a new group.
    public var groupId: String?
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @State private var name = ""
    @State private var memberIds: [String] = []
    @State private var maxAnswers = BotGroup.defaultMaxAnswers
    @State private var loaded = false
    /// The group as the sheet knows it from the server.
    @State private var base: Edit?
    @State private var saving = false
    @State private var created = false
    @State private var saver = Autosaver()
    @State private var error: AcornError?
    @State private var confirmDelete: ChatEntry?
    @Environment(\.undoHost) private var undoHost

    public init(groupId: String? = nil, memberIds: [String] = []) {
        self.groupId = groupId
        _memberIds = State(initialValue: memberIds)
    }

    private var group: BotGroup? { store.group(groupId) }
    private var isNew: Bool { groupId == nil }
    private var trimmedName: String { name.trimmingCharacters(in: .whitespaces) }
    private var countOK: Bool { (BotGroup.minMembers...BotGroup.maxMembers).contains(memberIds.count) }
    private var canSave: Bool { countOK && !saving && trimmedName.count <= 80 }

    /// What the sheet edits.
    private struct Edit: Equatable {
        var name: String
        var memberIds: [String]
        var maxAnswers: Int

        /// Only what differs from `old`; nil when nothing can or must be saved.
        func patch(from old: Edit?) -> GroupInput? {
            let name = name.trimmed
            guard let old, (BotGroup.minMembers...BotGroup.maxMembers).contains(memberIds.count), name.count <= 80 else { return nil }
            let patch = GroupInput(name: name.isEmpty || name == old.name.trimmed ? nil : name,
                                   memberIds: memberIds == old.memberIds ? nil : memberIds,
                                   maxAnswers: maxAnswers == old.maxAnswers ? nil : maxAnswers)
            return patch == GroupInput() ? nil : patch
        }
    }
    private var edit: Edit { Edit(name: name, memberIds: memberIds, maxAnswers: maxAnswers) }

    /// Takes over what changed elsewhere, but not what was edited here.
    private func follow(_ g: BotGroup) {
        guard let old = base else { return }
        name.follow(g.name, from: old.name)
        if memberIds == old.memberIds { memberIds = g.memberIds }
        if maxAnswers == old.maxAnswers { maxAnswers = g.maxAnswers }
        base = Edit(name: g.name, memberIds: g.memberIds, maxAnswers: g.maxAnswers)
    }

    /// The name the server gives a group without one.
    private var autoName: String {
        let names = memberIds.compactMap { store.bot($0)?.name }
        return names.isEmpty ? String(localized: "Name") : BotGroup.defaultName(names)
    }

    public var body: some View {
        editor.needsEverything(isNew ? String(localized: "New Group") : String(localized: "Edit Group"))
    }

    private var editor: some View {
        SheetScaffold(isNew ? String(localized: "New Group") : String(localized: "Edit Group"), size: CGSize(width: 520, height: 640),
                      cancelTitle: isNew ? String(localized: "Cancel") : nil,
                      confirm: isNew ? SheetConfirm(saving ? String(localized: "Creating…") : String(localized: "Create"), disabled: !canSave, action: create) : SheetConfirm(String(localized: "Done")) { dismiss() }) {
            form
        }
        .onAppear(perform: load)
        // The field takes the keyboard only when the sheet is gone.
        .onDisappear { if created { app.composerFocusToken += 1 } }
        .autosaves(edit, save: autosave)
        .onChange(of: group) { _, now in if let now, !saver.isSaving { follow(now) } }
    }

    private var form: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                HStack(spacing: 14) {
                    GroupAvatar(group: preview, size: 64)
                    TextField("Name", text: $name, prompt: Text(autoName))
                        .textFieldStyle(.plain).font(.acornDisplay(22)).padding(10)
                        .acornField()
                        .accessibilityIdentifier("group.name")
                }
                VStack(alignment: .leading, spacing: 8) {
                    HStack {
                        Text("Members").acornSectionLabel()
                        Spacer()
                        Text("\(memberIds.count) of \(BotGroup.maxMembers)").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                    }
                    VStack(spacing: 0) {
                        if (BotGroup.minMembers...BotGroup.maxMembers).contains(store.bots.count) {
                            allToggle
                            RowDivider(inset: 42)
                        }
                        ForEach(Array(store.bots.enumerated()), id: \.element.id) { i, bot in
                            if i > 0 { RowDivider(inset: 78) }
                            memberToggle(bot)
                        }
                    }
                    .acornField()
                    Text(memberNote).font(.acornCaption).foregroundStyle(countOK ? AcornColor.inkTertiary : AcornColor.amber)
                }
                VStack(alignment: .leading, spacing: 8) {
                    Text("Answers").acornSectionLabel()
                    Stepper(value: $maxAnswers, in: 1...max(1, min(BotGroup.maxMembers, max(memberIds.count, 1)))) {
                        Text(maxAnswers == 1 ? "Only the lead answers a message" : "Up to \(maxAnswers) bots answer a message")
                            .font(.acornCallout).foregroundStyle(AcornColor.ink)
                    }
                    Text("Bots you name with @ always answer.").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                }
                if let error { ErrorMessageView(error) }
                if let error = saver.error { ErrorMessageView(error) { autosave(closing: false) } }
                if !isNew {
                    Button("Delete Group", role: .destructive, action: delete)
                        .buttonStyle(.acornSecondary(small: true, tint: AcornColor.rust))
                        .confirmsDelete($confirmDelete, onDelete: { dismiss() }, onError: { error = $0 })
                }
            }
            #if os(iOS)
            .padding(20)
            #else
            .padding(24)
            #endif
        }
        .background(AcornColor.page)
        .onChange(of: memberIds.count) { _, n in if maxAnswers > max(1, n) { maxAnswers = max(1, n) } }
    }

    private var memberNote: String {
        if memberIds.count < BotGroup.minMembers { return String(localized: "Pick at least \(BotGroup.minMembers) bots. The first one you pick leads.") }
        if memberIds.count > BotGroup.maxMembers { return String(localized: "A group has at most \(BotGroup.maxMembers) bots.") }
        if memberIds.count == BotGroup.maxMembers, store.bots.count > BotGroup.maxMembers { return String(localized: "The group is full. Take a bot out to add another one.") }
        return String(localized: "The lead answers first and asks the others when they can help.")
    }

    /// The ones chosen keep their place, so the lead stays.
    private var allToggle: some View {
        let share = store.share(of: memberIds)
        return Button {
            withAnimation(Motion.quick) {
                memberIds = share == .all ? [] : memberIds + store.bots.map(\.id).filter { !memberIds.contains($0) }
            }
        } label: {
            HStack(spacing: 10) {
                ShareMark(share: share, tint: AcornColor.accent, size: 18).frame(width: 20)
                Text("All bots").font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink)
                Spacer(minLength: 4)
            }
            .groupRow(vertical: 9)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(share == .all ? [.isButton, .isSelected] : .isButton)
        .accessibilityIdentifier("group.all")
    }

    private func memberToggle(_ bot: Bot) -> some View {
        let index = memberIds.firstIndex(of: bot.id)
        let on = index != nil
        let isFull = !on && memberIds.count >= BotGroup.maxMembers
        return HStack(spacing: 10) {
            Button { toggle(bot.id) } label: {
                HStack(spacing: 10) {
                    Image(systemName: on ? "checkmark.circle.fill" : "circle")
                        .font(.system(size: 18))
                        .foregroundStyle(on ? AcornColor.accent : AcornColor.inkTertiary)
                        .contentTransition(.symbolEffect(.replace))
                        .frame(width: 20)
                    BlobView(avatar: bot.avatar, animated: false).frame(width: 26, height: 26)
                    VStack(alignment: .leading, spacing: 1) {
                        Text(bot.name).font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink).lineLimit(1)
                        Text(bot.role.isEmpty ? "@" + bot.handle : bot.role).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
                    }
                    Spacer(minLength: 4)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .disabled(isFull).opacity(isFull ? 0.45 : 1)
            .help(isFull ? "The group is full" : "")
            .accessibilityAddTraits(on ? [.isButton, .isSelected] : .isButton)
            if index == 0 {
                Text("Leads").font(.acornMicro.weight(.semibold)).foregroundStyle(AcornColor.accent)
                    .padding(.horizontal, 7).padding(.vertical, 2)
                    .background(AcornColor.accentSoft, in: Capsule())
                    .transition(.pop)
            } else if on {
                Button("Make Lead") { makeLead(bot.id) }
                    .buttonStyle(.acornLink)
                    .transition(.pop)
            }
        }
        .groupRow(vertical: 8)
        .accessibilityIdentifier("group.member.\(bot.handle)")
    }

    /// A group made of the picked bots, for the avatar preview.
    private var preview: BotGroup {
        BotGroup(id: groupId ?? "new", name: trimmedName, memberIds: memberIds, threadId: "", createdAt: .now, updatedAt: .now)
    }

    private func toggle(_ id: String) {
        Haptics.selection()
        withAnimation(Motion.quick) {
            if let i = memberIds.firstIndex(of: id) { memberIds.remove(at: i) } else { memberIds.append(id) }
        }
    }

    private func makeLead(_ id: String) {
        Haptics.selection()
        withAnimation(Motion.quick) {
            memberIds.removeAll { $0 == id }
            memberIds.insert(id, at: 0)
        }
    }

    private func load() {
        guard !loaded else { return }
        loaded = true
        if let group {
            name = group.name
            memberIds = group.memberIds
            maxAnswers = group.maxAnswers
            base = edit
        } else if memberIds.isEmpty, let open = app.selectedBot {
            // From a bot's chat: that bot leads.
            memberIds = [open.id]
        }
    }

    private func autosave(closing: Bool) {
        // A deleted group has nothing to save.
        guard let groupId, group != nil, edit.patch(from: base) != nil else { return }
        let sent = edit
        saver.save(onError: closing ? { store.report($0) } : nil) {
            let old = base
            guard let patch = sent.patch(from: old) else { return }
            base = sent
            do { follow(try await store.updateGroup(groupId, patch)) } catch {
                base = old
                throw error
            }
        }
    }

    private func create() {
        guard canSave else { return }
        saving = true
        error = nil
        Task {
            do {
                let g = try await store.createGroup(GroupInput(name: trimmedName.isEmpty ? nil : trimmedName, memberIds: memberIds, maxAnswers: maxAnswers))
                Haptics.success()
                app.open(group: g.id)
                created = true
                dismiss()
            } catch {
                self.error = AcornError.from(error)
            }
            saving = false
        }
    }

    private func delete() {
        guard let group else { return }
        if app.mustConfirm(.group(group)) { confirmDelete = .group(group); return }
        Task {
            do {
                try await app.delete(.group(group), host: undoHost)
                dismiss()
            } catch {
                self.error = AcornError.from(error)
            }
        }
    }
}
