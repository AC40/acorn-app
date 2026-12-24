import SwiftUI

/// A bot in the sidebar or the iPhone list.
public struct BotRow: View {
    public var bot: Bot
    public var compact: Bool
    /// False for the bot whose thread is open: what arrives there is on
    /// screen, and a badge would flash until the server hears it was read.
    public var showsUnread: Bool
    /// The selected row of the Mac sidebar. Its texts use the system's label
    /// styles, which turn light when the row has the accent colour behind it
    /// (a focused list); the app's own colours would stay dark or orange there.
    public var isSelected: Bool
    /// The row's ⌘ number, while ⌘ is held.
    public var number: Int?
    @Environment(AcornStore.self) private var store

    public init(bot: Bot, compact: Bool = false, showsUnread: Bool = true, isSelected: Bool = false, number: Int? = nil) {
        self.number = number
        self.bot = bot
        self.compact = compact
        self.showsUnread = showsUnread
        self.isSelected = isSelected
    }

    private func style(_ color: Color, selected: some ShapeStyle) -> AnyShapeStyle {
        isSelected ? AnyShapeStyle(selected) : AnyShapeStyle(color)
    }

    public var body: some View {
        if compact { sidebarRow } else { listRow }
    }

    /// The Mac sidebar row.
    private var sidebarRow: some View {
        let pending = store.pendingApprovals(thread: bot.threadId).count
        let unread = showsUnread ? bot.unreadCount : 0
        return HStack(spacing: 9) {
            BotAvatar(bot: bot, size: 30, showsStatus: true)
            VStack(alignment: .leading, spacing: 1) {
                HStack(spacing: 6) {
                    Text(bot.name).font(.acornBody.weight(.semibold)).foregroundStyle(style(AcornColor.ink, selected: .primary)).lineLimit(1)
                    MutedMark(chatId: bot.id)
                    Spacer(minLength: 4)
                    TaskCountBadge(chatId: bot.id, style: style(AcornColor.accent, selected: .secondary))
                    ChatRowTime(chatId: bot.id, at: bot.lastActivityAt, number: number).font(.acornMicro)
                        .foregroundStyle(style(number != nil || (unread > 0 && !quiet) ? AcornColor.accent : AcornColor.inkTertiary, selected: .secondary))
                }
                HStack(alignment: .top, spacing: 6) {
                    Text(preview)
                        .font(.acornCaption)
                        .foregroundStyle(style(bot.status.state.isBusy ? AcornColor.accent : AcornColor.inkSecondary, selected: .secondary))
                        .lineLimit(1)
                    Spacer(minLength: 0)
                    if pending > 0 {
                        Image(systemName: "hand.raised.fill").font(.system(size: 9)).foregroundStyle(AcornColor.onTint)
                            .frame(width: 17, height: 17).background(AcornColor.amber, in: Circle())
                            .accessibilityLabel("\(pending) approvals")
                    } else {
                        CountBadge(unread, quiet ? .quiet : .news)
                    }
                }
                // As tall as a badge with or without one, so a row keeps its
                // height when its unread count comes and goes.
                .frame(minHeight: textScaled(17), alignment: .center)
            }
        }
        .padding(.vertical, 3)
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("bot.\(bot.handle)")
    }

    /// The iPhone chat-list row: a large avatar, the name and the time on
    /// one line, two lines of the last message, the unread count.
    private var listRow: some View {
        let pending = store.pendingApprovals(thread: bot.threadId).count
        let unread = showsUnread ? bot.unreadCount : 0
        return HStack(alignment: .center, spacing: 12) {
            BotAvatar(bot: bot, size: 54, showsStatus: true)
            VStack(alignment: .leading, spacing: 2) {
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Text(bot.name).font(.acornHeadline).foregroundStyle(AcornColor.ink).lineLimit(1)
                    MutedMark(chatId: bot.id)
                    Spacer(minLength: 4)
                    TaskCountBadge(chatId: bot.id)
                    ChatRowTime(chatId: bot.id, at: bot.lastActivityAt).font(.acornCaption)
                        .foregroundStyle(unread > 0 && !quiet ? AcornColor.accent : AcornColor.inkTertiary)
                }
                HStack(alignment: .top, spacing: 8) {
                    Text(preview)
                        .font(.acornCallout)
                        .foregroundStyle(bot.status.state.isBusy ? AcornColor.accent : AcornColor.inkSecondary)
                        .lineLimit(2, reservesSpace: true)
                        .frame(maxWidth: .infinity, alignment: .topLeading)
                    if pending > 0 {
                        Image(systemName: "hand.raised.fill").font(.system(size: 11)).foregroundStyle(AcornColor.onTint)
                            .frame(width: 22, height: 22).background(AcornColor.amber, in: Circle())
                            .padding(.top, 8)
                    } else if unread > 0 {
                        Text(unread > 99 ? "99+" : "\(unread)")
                            .font(.system(.footnote, design: .rounded).weight(.semibold))
                            .foregroundStyle(quiet ? .white : AcornColor.onAccent)
                            .padding(.horizontal, 7).frame(minWidth: textScaled(22), minHeight: textScaled(22))
                            .background(quiet ? AcornColor.inkTertiary : AcornColor.accent, in: Capsule())
                            .padding(.top, 8)
                    }
                }
            }
            // The separator starts under the text, as in Messages and Telegram.
            .alignmentGuide(.listRowSeparatorLeading) { $0[.leading] }
        }
        .padding(.vertical, 4)
        .contentShape(Rectangle())
        // One short label for VoiceOver: name, time, the first line of the
        // message, what waits.
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(accessibilitySummary(pending: pending, unread: unread))
        .accessibilityIdentifier("bot.\(bot.handle)")
    }

    /// Muted or snoozed: its count is grey.
    private var quiet: Bool { store.isMuted(bot.id) || store.isSnoozed(bot.id) }

    private func accessibilitySummary(pending: Int, unread: Int) -> String {
        var parts = [bot.name]
        if let at = bot.lastActivityAt { parts.append(at.shortRelative) }
        let first = preview.split(whereSeparator: \.isNewline).first.map(String.init) ?? ""
        if !first.isEmpty { parts.append(first.count > 80 ? String(first.prefix(80)) + "…" : first) }
        let tasks = store.openTasks(chat: bot.id).count
        if tasks > 0 { parts.append(tasks == 1 ? "1 background task" : "\(tasks) background tasks") }
        if pending > 0 { parts.append(pending == 1 ? "1 approval waiting" : "\(pending) approvals waiting") }
        else if unread > 0 { parts.append(unread == 1 ? "1 unread" : "\(unread) unread") }
        if store.isMuted(bot.id) { parts.append("muted") }
        if store.isSnoozed(bot.id), let until = store.chatList.place(bot.id).snoozedUntil { parts.append("snoozed until \(SnoozeText.end(until))") }
        return parts.joined(separator: ", ")
    }

    var preview: String {
        switch bot.status.state {
        case .thinking: return bot.status.detail ?? "Thinking…"
        case .working: return bot.status.detail ?? "Working…"
        case .waitingApproval: return bot.status.detail ?? "Waiting for your approval"
        case .error: return bot.status.detail ?? "Something went wrong"
        default:
            let text = bot.lastItemPreview.map(PlainText.fromMarkdown) ?? ""
            return text.isEmpty ? bot.role : text
        }
    }
}

/// Create a bot (from a template or from scratch).
public struct NewBotSheet: View {
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @State private var name = ""
    @State private var role = ""
    @State private var instructions = ""
    @State private var avatar = Avatar.random()
    @State private var brain: Brain?
    @State private var template: BotTemplate?
    @State private var creating = false
    @State private var error: AcornError?
    @State private var showsPicker = false
    @State private var avatarEdited = false
    @State private var startAvatar: Avatar?

    public init() {}

    private var canCreate: Bool { !name.trimmingCharacters(in: .whitespaces).isEmpty && !creating }

    public var body: some View {
        #if os(macOS)
        // A plain panel: a NavigationStack toolbar in a Mac sheet draws tinted
        // title and button bars that do not match the app.
        VStack(spacing: 0) {
            HStack {
                Text("New Bot").font(.acornTitle).foregroundStyle(AcornColor.ink)
                Spacer()
            }
            .padding(.horizontal, 24).padding(.top, 20).padding(.bottom, 14)
            Divider()
            form
            Divider()
            HStack(spacing: 10) {
                Spacer()
                Button("Cancel") { dismiss() }.buttonStyle(.acornSecondary(small: true)).keyboardShortcut(.cancelAction)
                Button(creating ? "Creating…" : "Create") { create() }.buttonStyle(.acornPrimary(small: true))
                    .keyboardShortcut(.defaultAction).disabled(!canCreate)
            }
            .padding(.horizontal, 24).padding(.vertical, 14)
        }
        .background(AcornColor.canvas)
        .macSheetFrame(width: 720, height: 700, minWidth: 560, minHeight: 420)
        #else
        NavigationStack {
            form
            .navigationTitle("New Bot")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Create") { create() }.disabled(!canCreate)
                }
            }
        }
        #endif
    }

    private var form: some View {
            ScrollView {
                VStack(alignment: .leading, spacing: 20) {
                    if !store.templates.isEmpty {
                        VStack(alignment: .leading, spacing: 8) {
                            Text("Start from").acornSectionLabel()
                            ScrollView(.horizontal, showsIndicators: false) {
                                HStack(spacing: 10) {
                                    ForEach(store.templates) { t in
                                        Button { apply(t) } label: { TemplateCard(template: t, selected: template?.id == t.id) }.buttonStyle(.acornTile(Radius.l))
                                    }
                                }
                                .padding(.trailing, 28)
                            }
                            // The row runs on to the right: fade it out so the cut card reads as "more".
                            .mask(LinearGradient(stops: [.init(color: .black, location: 0), .init(color: .black, location: 0.93), .init(color: .clear, location: 1)],
                                                 startPoint: .leading, endPoint: .trailing))
                        }
                    }
                    ViewThatFits(in: .horizontal) {
                        HStack(alignment: .top, spacing: 24) { BlobEditor(avatar: $avatar, size: 110).frame(width: 300); fields.frame(minWidth: 300) }
                        VStack(spacing: 20) { BlobEditor(avatar: $avatar, size: 110); fields }
                    }
                    VStack(alignment: .leading, spacing: 6) {
                        Text("Instructions").acornSectionLabel()
                        TextEditor(text: $instructions)
                            .font(.acornBody).scrollContentBackground(.hidden).frame(minHeight: 120).padding(8)
                            .acornSurface(radius: Radius.m)
                            .overlay(alignment: .topLeading) {
                                if instructions.isEmpty {
                                    Text("Optional. How it should work, what it should focus on, and what it must never do.")
                                        .font(.acornBody).foregroundStyle(AcornColor.inkTertiary)
                                        .padding(.horizontal, 13).padding(.vertical, 8).allowsHitTesting(false)
                                }
                            }
                    }
                    if let error { ErrorMessageView(error) }
                }
                #if os(iOS)
                .padding(20)
                #else
                .padding(24)
                #endif
            }
            .background(AcornColor.canvas)
            .onChange(of: avatar) { _, new in
                if startAvatar == nil { startAvatar = new } else if new != template?.avatar { avatarEdited = true }
            }
            .task {
                startAvatar = avatar
                await store.loadTemplates()
                if brain == nil {
                    brain = Self.usualBrain(store.bots) ?? store.brains.agents.first.map { .acp($0.id, model: $0.models.first?.id) }
                        ?? store.brains.providers.first.map { .api($0.id, model: $0.models.first?.id) }
                }
            }
    }

    private var fields: some View {
        VStack(alignment: .leading, spacing: 10) {
            TextField("Name", text: $name, prompt: Text("Name"))
                .textFieldStyle(.plain).font(.acornDisplay(22)).padding(10)
                .acornSurface(radius: Radius.m)
            TextField("Role", text: $role, prompt: Text("What is it for?"), axis: .vertical)
                .textFieldStyle(.plain).lineLimit(2...3).padding(10)
                .acornSurface(radius: Radius.m)
            if let brain {
                Button { showsPicker = true } label: { BrainChipLabel(brain: brain) }
                    .buttonStyle(.plain)
                    .popover(isPresented: $showsPicker) {
                        BrainPicker(current: brain) { self.brain = $0 }.presentationCompactAdaptation(.sheet)
                    }
            }
        }
    }

    /// The brain most of the bots use. (The first bot in the list is the one
    /// that spoke last, and its brain may be one the user only tried out.)
    static func usualBrain(_ bots: [Bot]) -> Brain? {
        var counts: [Brain: Int] = [:]
        for b in bots { counts[b.brain, default: 0] += 1 }
        let best = counts.values.max() ?? 0
        return bots.first { counts[$0.brain] == best }?.brain
    }

    func apply(_ t: BotTemplate) {
        Haptics.selection()
        // Keep what the user typed: a template replaces only empty fields
        // and the values a previous template put there.
        let old = template
        withAnimation(Motion.gentle(Motion.standard)) {
            if name.trimmingCharacters(in: .whitespaces).isEmpty || name == old?.name { name = t.name }
            if role.trimmingCharacters(in: .whitespaces).isEmpty || role == old?.role { role = t.role }
            if instructions.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || instructions == old?.instructions { instructions = t.instructions }
            if !avatarEdited || avatar == old?.avatar { avatar = t.avatar; avatarEdited = false }
            template = t
        }
    }

    func create() {
        creating = true
        Task {
            do {
                let bot = try await store.createBot(BotInput(name: name.trimmingCharacters(in: .whitespaces), role: role, avatar: avatar,
                                                             instructions: instructions, brain: brain, permissions: template?.permissions))
                for r in template?.suggestedRoutines ?? [] {
                    var input = r
                    input.botId = bot.id
                    _ = try? await store.saveRoutine(id: nil, input)
                }
                Haptics.success()
                app.open(bot: bot.id)
                dismiss()
                // The first thing to do with a new bot is to write to it.
                Task { @MainActor in
                    try? await Task.sleep(for: .milliseconds(600))
                    app.composerFocusToken += 1
                }
            } catch {
                self.error = AcornError.from(error)
            }
            creating = false
        }
    }
}

/// Server name with live connection status (sidebar footer, settings).
public struct ServerStatusLabel: View {
    @Environment(AcornStore.self) private var store
    public init() {}
    public var body: some View {
        HStack(spacing: 7) {
            Circle().fill(color).frame(width: 7, height: 7)
            Text(store.serverInfo?.name ?? store.account.serverName).font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
            Spacer(minLength: 0)
            Text(stateText).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
        }
        .accessibilityElement(children: .combine)
    }

    var color: Color {
        switch store.streamState {
        case .connected: return AcornColor.moss
        case .connecting, .idle: return AcornColor.amber
        case .waiting, .unauthorized: return AcornColor.rust
        }
    }

    var stateText: String {
        switch store.streamState {
        case .connected: return "Live"
        case .connecting, .idle: return "Connecting"
        case .waiting: return "Offline"
        case .unauthorized: return "Signed out"
        }
    }
}
