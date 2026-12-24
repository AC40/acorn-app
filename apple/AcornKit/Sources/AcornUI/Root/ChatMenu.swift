import AcornBlob
import SwiftUI

// The pieces around a chat's menu (`ChatMenuItems` in AppMenus.swift): how long
// to snooze it, the sheets and questions its items open, and the list's titles.

/// Snooze for a while, until a time, or end it.
struct SnoozeMenu: View {
    var target: SnoozeTarget
    /// The end of a snooze that runs now.
    var until: Date?
    @Environment(AppModel.self) private var app

    var body: some View {
        Menu("Snooze", systemImage: "moon.zzz") {
            if let until {
                Button("End Snooze (\(SnoozeText.end(until)))", systemImage: "sun.max") { app.snooze(target, until: nil) }
                Divider()
            }
            SnoozeButtons(target: target)
        }
    }
}

/// The offered times, for a menu or a dialog.
struct SnoozeButtons: View {
    var target: SnoozeTarget
    @Environment(AppModel.self) private var app

    var body: some View {
        ForEach(SnoozeChoice.offered(), id: \.choice) { c in
            Button(c.choice.title) { app.snooze(target, until: c.date) }
        }
        Button("Pick a Time…") { app.snoozing = target }
    }
}

// MARK: - Sheets and dialogs

extension View {
    /// The sheets, names and questions the chat menus open. Once per window.
    func chatSheets() -> some View { modifier(ChatSheets()) }

    /// Asks before a delete that must be confirmed.
    func confirmsDelete(_ pending: Binding<Deletion?>, onDelete: @escaping () -> Void = {}, onError: ((AcornError) -> Void)? = nil) -> some View {
        modifier(ConfirmsDelete(pending: pending, onDelete: onDelete, onError: onError))
    }
}

private struct ConfirmsDelete: ViewModifier {
    @Binding var pending: Deletion?
    var onDelete: () -> Void
    var onError: ((AcornError) -> Void)?
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @Environment(\.undoHost) private var host

    func body(content: Content) -> some View {
        content.confirmationDialog(title, isPresented: Binding(get: { pending != nil }, set: { if !$0 { pending = nil } }), titleVisibility: .visible, presenting: pending) { d in
            Button("Delete", role: .destructive) {
                Task {
                    do { try await app.delete(d, host: host); onDelete() } catch {
                        if let onError { onError(AcornError.from(error)) } else { store.report(error) }
                    }
                }
            }
        } message: { d in Text(message(d)) }
    }

    private var title: String {
        switch pending {
        case .bot(let b): "Delete \(b.name)?"
        case .group(let g): "Delete \(g.name)?"
        default: "Delete?"
        }
    }

    private func message(_ d: Deletion) -> String {
        let isGroup = if case .group = d { true } else { false }
        guard store.supportsChatList else {
            return isGroup ? "The group and its chat go away. Its bots stay, with their own chats."
                : "The bot stops and its files are archived on the server."
        }
        return (isGroup ? "The group is working now." : "The bot is working now.")
            + " Deleting it stops the work. You can bring it back for 30 days in Settings › Deleted."
    }
}

private struct ChatSheets: ViewModifier {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var name = ""

    func body(content: Content) -> some View {
        @Bindable var app = app
        content
            .sheet(item: $app.snoozing) { t in SnoozeSheet(target: t).environment(store).environment(app) }
            .sheet(item: $app.duplicatingBot) { b in DuplicateBotSheet(botId: b.id).environment(store).environment(app) }
            .confirmsDelete($app.confirmingDelete)
            .alert(sectionTitle, isPresented: Binding(get: { app.namingSection != nil }, set: { if !$0 { app.namingSection = nil } }), presenting: app.namingSection) { naming in
                TextField("Name", text: $name)
                Button("Cancel", role: .cancel) {}
                Button("Save") { save(naming) }
            }
            .onChange(of: app.namingSection) { _, naming in
                if case .rename(let s) = naming { name = s.name } else if naming != nil { name = "" }
            }
            #if os(iOS)
            // The Mac renames in the row.
            .alert("Rename", isPresented: Binding(get: { app.renamingChat != nil }, set: { if !$0 { app.renamingChat = nil } }), presenting: store.chat(app.renamingChat)) { chat in
                TextField("Name", text: $name)
                Button("Cancel", role: .cancel) {}
                Button("Save") { app.rename(chat, to: name) }
            }
            .onChange(of: app.renamingChat) { _, id in if let chat = store.chat(id) { name = chat.name } }
            #endif
    }

    private var sectionTitle: String {
        if case .rename = app.namingSection { "Rename Section" } else { "New Section" }
    }

    private func save(_ naming: SectionNaming) {
        let name = name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty else { return }
        switch naming {
        case .new(let chatId): app.run { try await $0.addSection(name: name, chatIds: chatId.map { [$0] } ?? []) }
        case .rename(let s): app.run { try await $0.updateSection(s.id, name: name) }
        }
    }
}

/// The offered times as rows, and a date and time of one's own.
struct SnoozeSheet: View {
    var target: SnoozeTarget
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var date = SnoozeChoice.tomorrow.date() ?? Date().addingTimeInterval(86400)

    var body: some View {
        SheetScaffold(title, size: CGSize(width: 400, height: 420),
                      confirm: SheetConfirm("Snooze", disabled: date <= Date()) { pick(date) }) {
            Form {
                Section {
                    ForEach(SnoozeChoice.offered(), id: \.choice) { c in
                        Button { pick(c.date) } label: {
                            HStack {
                                Text(c.choice.title).foregroundStyle(AcornColor.ink)
                                Spacer()
                                Text(SnoozeText.end(c.date)).foregroundStyle(AcornColor.inkTertiary)
                            }
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityIdentifier("snooze.\(c.choice.rawValue)")
                    }
                }
                Section {
                    DatePicker("Until", selection: $date, in: Date()..., displayedComponents: [.date, .hourAndMinute])
                } footer: {
                    Text(footer).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                }
            }
            .formStyle(.grouped)
        }
        #if os(iOS)
        .presentationDetents([.fraction(0.62), .large])
        #endif
    }

    private var title: String {
        if case .chat(let id) = target, let name = store.chat(id)?.name { "Snooze \(name)" } else { "Snooze" }
    }

    private var footer: String {
        if case .chat = target { "It stays quiet and at the end of the list until then. Approvals and questions still come through." }
        else { "The note leaves the inbox and comes back unread." }
    }

    private func pick(_ date: Date) {
        app.snooze(target, until: date)
        dismiss()
    }
}

/// A new bot like this one.
struct DuplicateBotSheet: View {
    var botId: String
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var name = ""
    @State private var memory = false
    @State private var working = false
    @State private var error: AcornError?

    var body: some View {
        let bot = store.bot(botId)
        SheetScaffold("Duplicate \(bot?.name ?? "Bot")", size: CGSize(width: 440, height: 290),
                      confirm: SheetConfirm(working ? "Duplicating…" : "Duplicate", disabled: working || trimmed.isEmpty, action: duplicate)) {
            Form {
                Section {
                    TextField("Name", text: $name).accessibilityIdentifier("duplicate.name")
                    Toggle("Copy its memory", isOn: $memory).tint(AcornColor.moss).accessibilityIdentifier("duplicate.memory")
                } footer: {
                    Text("The copy gets the brain, instructions, permissions, rules and connections. Chat, files, routines and Apple data stay with \(bot?.name ?? "the bot").")
                        .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                }
                if let error { Section { ErrorMessageView(error) } }
            }
            .formStyle(.grouped)
        }
        .onAppear { if name.isEmpty, let bot { name = "\(bot.name) copy" } }
        #if os(iOS)
        .presentationDetents([.medium, .large])
        #endif
    }

    private var trimmed: String { name.trimmingCharacters(in: .whitespacesAndNewlines) }

    private func duplicate() {
        guard !working, !trimmed.isEmpty else { return }
        working = true
        error = nil
        Task {
            do {
                let copy = try await store.duplicateBot(botId, name: trimmed, memory: memory)
                Haptics.success()
                dismiss()
                app.open(bot: copy.id)
            } catch { self.error = AcornError.from(error) }
            working = false
        }
    }
}

// MARK: - Row pieces

/// The right end of a row's first line: the time of the last news, the end
/// of a snooze, or the row's ⌘ number.
struct ChatRowTime: View {
    var chatId: String
    var at: Date?
    var number: Int?
    @Environment(AcornStore.self) private var store

    var body: some View {
        let place = store.chatList.place(chatId)
        if let number {
            Text("⌘\(number)").monospacedDigit().accessibilityHidden(true)
        } else if place.isSnoozed(), let until = place.snoozedUntil {
            HStack(spacing: 3) {
                Image(systemName: "moon.zzz")
                Text(SnoozeText.end(until))
            }
            .lineLimit(1)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel("Snoozed until \(SnoozeText.end(until))")
        } else if let at {
            RelativeTime(at)
        }
    }
}

/// A small bell with a line through it, next to a muted chat's name.
struct MutedMark: View {
    var chatId: String
    @Environment(AcornStore.self) private var store

    var body: some View {
        if store.isMuted(chatId) {
            Image(systemName: "bell.slash.fill").font(.system(size: 9)).foregroundStyle(.tertiary).accessibilityLabel("Muted")
        }
    }
}

/// On the iPhone the whole row of a title takes the touch.
private struct PartHeaderFrame: ViewModifier {
    func body(content: Content) -> some View {
        #if os(iOS)
        content.frame(maxWidth: .infinity, minHeight: 44, alignment: .bottomLeading)
        #else
        if TextScale.current == 1 { content } else { content.font(.system(size: 11, weight: .semibold)) }
        #endif
    }
}

/// The title of a part of the sidebar that folds with a click: the title, a
/// chevron, and, while folded, what the part keeps from view.
struct SidebarFoldHeader<Badge: View>: View {
    var title: String
    var folded: Bool
    /// For VoiceOver, while folded: ", 2 unread".
    var news = ""
    var identifier: String
    var toggle: () -> Void
    @ViewBuilder var badge: () -> Badge

    var body: some View {
        Button(action: toggle) {
            HStack(spacing: 5) {
                Text(title).lineLimit(1)
                Image(systemName: "chevron.right").font(.system(size: 8, weight: .bold))
                    .rotationEffect(.degrees(folded ? 0 : 90))
                if folded { badge() }
            }
            .modifier(PartHeaderFrame())
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(title), \(folded ? "folded" : "open")\(folded ? news : "")")
        .accessibilityHint(folded ? "Opens the section" : "Folds the section")
        .accessibilityIdentifier(identifier)
    }
}

/// The title of a part of the list. A section folds with a click.
struct ChatPartHeader: View {
    var part: ChatLayout.Part
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store

    private var folds: Bool {
        switch part.kind {
        case .section, .snoozed, .hidden: true
        case .pinned, .rest: false
        }
    }

    var body: some View {
        if folds {
            SidebarFoldHeader(title: title, folded: part.folded, news: accessibilityNews, identifier: "section.\(title)", toggle: toggle) { badge }
            .contextMenu { if case .section(let id) = part.kind, let s = store.chatList.sections.first(where: { $0.id == id }) { menu(s) } }
        } else {
            Text(title).modifier(PartHeaderFrame()).accessibilityAddTraits(.isHeader)
        }
    }

    private var title: String {
        switch part.kind {
        case .snoozed, .hidden: "\(part.title) (\(part.entries.count))"
        default: part.title
        }
    }

    private var waits: Bool { !store.chatsWithApprovals.isDisjoint(with: part.entries.map(\.id)) }
    private var unread: Int { part.kind == .snoozed ? 0 : part.entries.reduce(0) { $0 + $1.unreadCount } }
    private var accessibilityNews: String {
        guard part.folded else { return "" }
        return waits ? ", an approval waits" : unread > 0 ? ", \(unread) unread" : ""
    }

    /// What a folded part keeps from view.
    @ViewBuilder private var badge: some View {
        if waits {
            Image(systemName: "hand.raised.fill").font(.system(size: 8)).foregroundStyle(AcornColor.onTint)
                .frame(width: 15, height: 15).background(AcornColor.amber, in: Circle())
        } else {
            CountBadge(unread)
        }
    }

    private func toggle() {
        withAnimation(Motion.gentle(part.folded ? Motion.expand : Motion.collapse)) {
            switch part.kind {
            case .section(let id): app.run { try await $0.updateSection(id, folded: !part.folded) }
            case .snoozed: app.chatPrefs.showsSnoozed.toggle()
            case .hidden: app.chatPrefs.showsHidden.toggle()
            case .pinned, .rest: break
            }
        }
    }

    @ViewBuilder private func menu(_ s: ChatSection) -> some View {
        let sections = store.chatList.sections
        let i = sections.firstIndex(of: s) ?? 0
        Button("Rename…", systemImage: "pencil") { app.namingSection = .rename(s) }
        Button("Move Up", systemImage: "arrow.up") { app.run { try await $0.updateSection(s.id, index: i - 1) } }.disabled(i == 0)
        Button("Move Down", systemImage: "arrow.down") { app.run { try await $0.updateSection(s.id, index: i + 1) } }.disabled(i >= sections.count - 1)
        Divider()
        // The bots in it go back to the list: nothing is lost, so nothing is asked.
        Button("Remove Section", systemImage: "folder.badge.minus") { app.run { try await $0.deleteSection(s.id) } }
    }
}

/// A part with nothing in it.
struct ChatPartNote: View {
    var part: ChatLayout.Part
    @Environment(AppModel.self) private var app

    /// Short: a row of the Mac sidebar has one line.
    private static let emptySection: String = {
        #if os(macOS)
        "Right-click a bot to move it here"
        #else
        "Touch and hold a bot to move it here"
        #endif
    }()

    var body: some View {
        if app.chatPrefs.unreadOnly, app.visibleChats.isEmpty {
            HStack(spacing: 8) {
                Text("Nothing unread")
                Button("Show All") { app.chatPrefs.unreadOnly = false }.buttonStyle(.plain).foregroundStyle(AcornColor.accent)
            }
            .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
        } else if case .section = part.kind, !part.folded, part.entries.isEmpty {
            Text(Self.emptySection).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                .fixedSize(horizontal: false, vertical: true)
        }
    }
}
