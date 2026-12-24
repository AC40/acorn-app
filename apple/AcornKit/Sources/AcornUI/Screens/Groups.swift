import SwiftUI

// MARK: - Row

/// A group in the sidebar or the iPhone list: the members' stack, the name,
/// the last message or who answers now.
public struct GroupRow: View {
    public var group: BotGroup
    public var compact: Bool
    public var showsUnread: Bool
    public var isSelected: Bool
    public var number: Int?
    @Environment(AcornStore.self) private var store

    public init(group: BotGroup, compact: Bool = false, showsUnread: Bool = true, isSelected: Bool = false, number: Int? = nil) {
        self.number = number
        self.group = group
        self.compact = compact
        self.showsUnread = showsUnread
        self.isSelected = isSelected
    }

    private func style(_ color: Color, selected: some ShapeStyle) -> AnyShapeStyle {
        isSelected ? AnyShapeStyle(selected) : AnyShapeStyle(color)
    }

    private var busy: Bool { group.status.state.isBusy }
    /// Muted: its count is grey.
    private var quiet: Bool { store.isMuted(group.id) }

    public var body: some View {
        let pending = store.pendingApprovals(thread: group.threadId).count
        let unread = showsUnread ? group.unreadCount : 0
        if compact {
            HStack(spacing: 9) {
                GroupAvatar(group: group, size: 30, showsStatus: true)
                VStack(alignment: .leading, spacing: 1) {
                    HStack(spacing: 6) {
                        Text(group.name).font(.acornBody.weight(.semibold)).foregroundStyle(style(AcornColor.ink, selected: .primary)).lineLimit(1)
                        MutedMark(chatId: group.id)
                        Spacer(minLength: 4)
                        TaskCountBadge(chatId: group.id, style: style(AcornColor.accent, selected: .secondary))
                        ChatRowTime(at: group.lastActivityAt, number: number).font(.acornMicro)
                            .foregroundStyle(style(number != nil || (unread > 0 && !quiet) ? AcornColor.accent : AcornColor.inkTertiary, selected: .secondary))
                    }
                    HStack(alignment: .top, spacing: 6) {
                        Text(preview).font(.acornCaption)
                            .foregroundStyle(style(busy ? AcornColor.accent : AcornColor.inkSecondary, selected: .secondary))
                            .lineLimit(1)
                        Spacer(minLength: 0)
                        badge(pending: pending, unread: unread, size: 17)
                    }
                    .frame(minHeight: textScaled(17), alignment: .center)
                }
            }
            .padding(.vertical, 3)
            .contentShape(Rectangle())
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(summary(pending: pending, unread: unread))
            .accessibilityIdentifier("group.\(group.id)")
        } else {
            HStack(alignment: .center, spacing: 12) {
                GroupAvatar(group: group, size: 54, showsStatus: true)
                VStack(alignment: .leading, spacing: 2) {
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        Text(group.name).font(.acornHeadline).foregroundStyle(AcornColor.ink).lineLimit(1)
                        MutedMark(chatId: group.id)
                        Spacer(minLength: 4)
                        TaskCountBadge(chatId: group.id)
                        ChatRowTime(at: group.lastActivityAt).font(.acornCaption)
                            .foregroundStyle(unread > 0 && !quiet ? AcornColor.accent : AcornColor.inkTertiary)
                    }
                    HStack(alignment: .top, spacing: 8) {
                        Text(preview).font(.acornCallout)
                            .foregroundStyle(busy ? AcornColor.accent : AcornColor.inkSecondary)
                            .lineLimit(2, reservesSpace: true)
                            .frame(maxWidth: .infinity, alignment: .topLeading)
                        badge(pending: pending, unread: unread, size: 22).padding(.top, 8)
                    }
                }
                .alignmentGuide(.listRowSeparatorLeading) { $0[.leading] }
            }
            .padding(.vertical, 4)
            .contentShape(Rectangle())
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(summary(pending: pending, unread: unread))
            .accessibilityIdentifier("group.\(group.id)")
        }
    }

    @ViewBuilder private func badge(pending: Int, unread: Int, size: CGFloat) -> some View {
        if pending > 0 {
            Image(systemName: "hand.raised.fill").font(.system(size: size * 0.52)).foregroundStyle(AcornColor.onTint)
                .frame(width: textScaled(size), height: textScaled(size)).background(AcornColor.amber, in: Circle())
        } else if compact {
            CountBadge(unread, quiet ? .quiet : .news)
        } else if unread > 0 {
            Text(unread > 99 ? "99+" : "\(unread)")
                .font(.system(.footnote, design: .rounded).weight(.semibold))
                .foregroundStyle(quiet ? .white : AcornColor.onAccent)
                .padding(.horizontal, 7).frame(minWidth: size, minHeight: size)
                .background(quiet ? AcornColor.inkTertiary : AcornColor.accent, in: Capsule())
        }
    }

    /// Who answers now while the group works; else the last message; else the members.
    var preview: String {
        let who = store.bot(group.status.botId)?.name
        switch group.status.state {
        case .thinking: return who.map { "\($0) is thinking…" } ?? "Thinking…"
        case .working: return who.map { "\($0) is working…" } ?? "Working…"
        case .waitingApproval: return group.status.detail ?? "Waiting for your approval"
        case .error: return group.status.detail ?? "Something went wrong"
        default:
            let text = group.lastItemPreview.map(PlainText.fromMarkdown) ?? ""
            return text.isEmpty ? store.members(of: group).map(\.name).formatted(.list(type: .and)) : text
        }
    }

    private func summary(pending: Int, unread: Int) -> String {
        var parts = [group.name, "group of \(group.memberIds.count) bots"]
        if let at = group.lastActivityAt { parts.append(at.shortRelative) }
        let first = preview.split(whereSeparator: \.isNewline).first.map(String.init) ?? ""
        if !first.isEmpty { parts.append(first.count > 80 ? String(first.prefix(80)) + "…" : first) }
        if pending > 0 { parts.append(pending == 1 ? "1 approval waiting" : "\(pending) approvals waiting") }
        else if unread > 0 { parts.append(unread == 1 ? "1 unread" : "\(unread) unread") }
        if store.isMuted(group.id) { parts.append("muted") }
        return parts.joined(separator: ", ")
    }
}

extension ChatEntry {
    /// The sidebar selection that opens this chat.
    var sidebarItem: SidebarItem {
        switch self {
        case .bot(let b): .bot(b.id)
        case .group(let g): .group(g.id)
        }
    }
}

/// One line of the chat list: a bot or a group.
struct ChatRow: View {
    var entry: ChatEntry
    var compact = false
    var showsUnread = true
    var isSelected = false
    var number: Int?

    var body: some View {
        switch entry {
        case .bot(let bot): BotRow(bot: bot, compact: compact, showsUnread: showsUnread, isSelected: isSelected, number: number)
        case .group(let group): GroupRow(group: group, compact: compact, showsUnread: showsUnread, isSelected: isSelected, number: number)
        }
    }
}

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

#if os(macOS)
/// The group's title in the toolbar: its stack, its name, who answers now.
struct MacGroupTitle: View {
    var group: BotGroup
    /// Room in the toolbar. An item that does not fit there goes into the ">>" menu.
    var room: CGFloat = 360
    @Environment(AcornStore.self) private var store

    var body: some View {
        HStack(spacing: 7) {
            GroupAvatar(group: group, size: 22)
            Text(group.name).font(.acornHeadline).foregroundStyle(AcornColor.ink).lineLimit(1).layoutPriority(1)
            if let status = GroupStatusText.text(group, store: store) {
                TitleStatus(text: status, tint: group.status.state == .waitingApproval ? AcornColor.amber : AcornColor.inkSecondary)
            }
        }
        .frame(maxWidth: min(360, room))
        .fixedSize()
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
    }
}
#endif

enum GroupStatusText {
    /// "Ana is thinking · 1 queued"; nil while the group waits for you.
    static func text(_ group: BotGroup, store: AcornStore) -> String? {
        let s = group.status
        guard s.state != .idle || s.queueLength > 0 else { return nil }
        let who = store.bot(s.botId)?.name
        var text: String
        switch s.state {
        case .thinking: text = who.map { "\($0) is thinking" } ?? "Thinking"
        case .working: text = who.map { "\($0) is working" } ?? "Working"
        case .waitingApproval:
            let need = s.detail == BotStatus.asksDetail ? "your answer" : "your approval"
            text = who.map { "\($0) needs \(need)" } ?? "Needs \(need)"
        case .error: text = s.detail ?? "Something went wrong"
        default: text = s.state.label
        }
        if s.queueLength > 0 { text += " · \(s.queueLength) queued" }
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
                section("Members", action: ("Edit", { app.editGroup = .init(groupId: group.id) })) {
                    ForEach(Array(members.enumerated()), id: \.element.id) { i, bot in
                        Button { app.open(bot: bot.id) } label: { memberRow(bot, lead: i == 0) }
                            .buttonStyle(.acornRow)
                            .help("Open \(bot.name)")
                    }
                }
                section("How it answers") {
                    Text(howItAnswers(lead: members.first))
                        .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .padding(16)
            #if os(iOS)
            .frame(maxWidth: 640)
            .frame(maxWidth: .infinity)
            #endif
        }
        #if os(iOS)
        .background(AcornColor.canvas)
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
        let lead = lead?.name ?? "The first member"
        return "\(lead) answers first and asks others when they can help. Up to \(n) bots answer a message. "
            + "Type @ to ask someone directly, or @everyone to ask all."
    }

    #if os(iOS)
    private var card: some View {
        VStack(spacing: 10) {
            GroupAvatar(group: group, size: 104)
            Text(group.name).font(.acornDisplay(26)).multilineTextAlignment(.center)
            if let status = GroupStatusText.text(group, store: store) {
                Text(status).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            } else {
                Text("\(group.memberIds.count) bots").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            }
            Button { app.editGroup = .init(groupId: group.id) } label: {
                Label("Edit", systemImage: "pencil")
                    .font(.acornCallout.weight(.medium))
                    .padding(.horizontal, 16).frame(height: textScaled(38))
            }
            .buttonStyle(.glass)
            .padding(.top, 4)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 8)
    }
    #endif

    private func section<C: View>(_ title: String, action: (String, () -> Void)? = nil, @ViewBuilder content: () -> C) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(title).acornSectionLabel()
                    #if os(iOS)
                    .padding(.leading, 14)
                    #endif
                Spacer()
                if let action {
                    Button(action.0, action: action.1).buttonStyle(.acornLink)
                        #if os(iOS)
                        .padding(.trailing, 14)
                        #endif
                }
            }
            #if os(iOS)
            VStack(alignment: .leading, spacing: 10) { content() }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(14)
                .background(AcornColor.surface, in: RoundedRectangle(cornerRadius: Radius.l, style: .continuous))
            #else
            VStack(alignment: .leading, spacing: 10) { content() }
            #endif
        }
    }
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
    @State private var saver = Autosaver()
    @State private var error: AcornError?
    @State private var confirmDelete: Deletion?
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
        return names.isEmpty ? "Name" : BotGroup.defaultName(names)
    }

    public var body: some View {
        SheetScaffold(isNew ? "New Group" : "Edit Group", size: CGSize(width: 520, height: 640),
                      cancelTitle: isNew ? "Cancel" : nil,
                      confirm: isNew ? SheetConfirm(saving ? "Creating…" : "Create", disabled: !canSave, action: create) : SheetConfirm("Done") { dismiss() }) {
            form
        }
        .onAppear(perform: load)
        .autosaves(edit, save: autosave)
        .onChange(of: group) { _, now in if let now, !saver.isSaving { follow(now) } }
        .confirmsDelete($confirmDelete, onDelete: { dismiss() }, onError: { error = $0 })
    }

    private var form: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                HStack(spacing: 14) {
                    GroupAvatar(group: preview, size: 64)
                    TextField("Name", text: $name, prompt: Text(autoName))
                        .textFieldStyle(.plain).font(.acornDisplay(22)).padding(10)
                        .acornSurface(radius: Radius.m)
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
                    .acornSurface(radius: Radius.m)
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
                }
            }
            #if os(iOS)
            .padding(20)
            #else
            .padding(24)
            #endif
        }
        .background(AcornColor.canvas)
        .onChange(of: memberIds.count) { _, n in if maxAnswers > max(1, n) { maxAnswers = max(1, n) } }
    }

    private var memberNote: String {
        if memberIds.count < BotGroup.minMembers { return "Pick at least \(BotGroup.minMembers) bots. The first one you pick leads." }
        if memberIds.count > BotGroup.maxMembers { return "A group has at most \(BotGroup.maxMembers) bots." }
        if memberIds.count == BotGroup.maxMembers, store.bots.count > BotGroup.maxMembers { return "The group is full. Take a bot out to add another one." }
        return "The lead answers first and asks the others when they can help."
    }

    /// The ones chosen keep their place, so the lead stays.
    private var allToggle: some View {
        let share = store.share(of: memberIds)
        return Button {
            withAnimation(Motion.gentle(Motion.quick)) {
                memberIds = share == .all ? [] : memberIds + store.bots.map(\.id).filter { !memberIds.contains($0) }
            }
        } label: {
            HStack(spacing: 10) {
                ShareMark(share: share, tint: AcornColor.accent, size: 18).frame(width: 20)
                Text("All bots").font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink)
                Spacer(minLength: 4)
            }
            .padding(.horizontal, 12).padding(.vertical, 9)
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
        .padding(.horizontal, 12).padding(.vertical, 8)
        .accessibilityIdentifier("group.member.\(bot.handle)")
    }

    /// A group made of the picked bots, for the avatar preview.
    private var preview: BotGroup {
        BotGroup(id: groupId ?? "new", name: trimmedName, memberIds: memberIds, threadId: "", createdAt: .now, updatedAt: .now)
    }

    private func toggle(_ id: String) {
        Haptics.selection()
        withAnimation(Motion.gentle(Motion.quick)) {
            if let i = memberIds.firstIndex(of: id) { memberIds.remove(at: i) } else { memberIds.append(id) }
        }
    }

    private func makeLead(_ id: String) {
        Haptics.selection()
        withAnimation(Motion.gentle(Motion.quick)) {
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
                dismiss()
                Task { @MainActor in
                    try? await Task.sleep(for: .milliseconds(600))
                    app.composerFocusToken += 1
                }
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

/// The name over a search hit: the bot, and in a group "Ana in Trip".
enum SearchHitTitle {
    @MainActor static func title(_ hit: SearchHit, store: AcornStore) -> String {
        let author = hit.author.type == .user ? "You" : (store.bot(hit.botId)?.name ?? hit.author.name ?? "Bot")
        guard let group = hit.groupName ?? store.group(hit.groupId)?.name else { return store.bot(hit.botId)?.name ?? "Bot" }
        return "\(author) in \(group)"
    }
}
