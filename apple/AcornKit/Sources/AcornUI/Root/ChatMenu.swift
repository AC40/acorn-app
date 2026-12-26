import AcornBlob
import SwiftUI

// The pieces around a chat's menu (`ChatMenuItems` in AppMenus.swift): the
// sheets and questions its items open, and the list's titles. And the snooze of
// an inbox note.

/// Snooze a note for a while, until a time, or end it.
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

    /// Asks for the new name of a chat, where no row can turn into a field.
    func renameDialog() -> some View { modifier(RenameDialog()) }

    /// Asks before the delete of a chat that must be confirmed. Put it on the
    /// button that deletes: on the iPhone the question points at it. A question for the
    /// `wholeWindow` has no such button and stands in the middle there.
    func confirmsDelete(_ pending: Binding<ChatEntry?>, wholeWindow: Bool = false, onDelete: @escaping () -> Void = {}, onError: ((AcornError) -> Void)? = nil) -> some View {
        modifier(ConfirmsDelete(pending: pending, wholeWindow: wholeWindow, onDelete: onDelete, onError: onError))
    }
}

private struct ConfirmsDelete: ViewModifier {
    @Binding var pending: ChatEntry?
    var wholeWindow: Bool
    var onDelete: () -> Void
    var onError: ((AcornError) -> Void)?
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @Environment(\.undoHost) private var host

    func body(content: Content) -> some View {
        let asks = Binding(get: { pending != nil }, set: { if !$0 { pending = nil } })
        #if os(iOS)
        if wholeWindow {
            content.alert(title, isPresented: asks, presenting: pending) { chat in
                button(chat)
                Button("Cancel", role: .cancel) {}
            } message: { Text(message($0)) }
        } else {
            content.confirmationDialog(title, isPresented: asks, titleVisibility: .visible, presenting: pending, actions: button) { Text(message($0)) }
        }
        #else
        content.confirmationDialog(title, isPresented: asks, titleVisibility: .visible, presenting: pending, actions: button) { Text(message($0)) }
        #endif
    }

    private func button(_ chat: ChatEntry) -> some View {
        Button("Delete", role: .destructive) {
            Task {
                do { try await app.delete(.chat(chat), host: host); onDelete() } catch {
                    if let onError { onError(AcornError.from(error)) } else { store.report(error) }
                }
            }
        }
    }

    private var title: String { pending.map { String(localized: "Delete \($0.name)?") } ?? String(localized: "Delete?") }

    private func message(_ chat: ChatEntry) -> String {
        let isGroup = if case .group = chat { true } else { false }
        return (isGroup ? String(localized: "The group is working now.") : String(localized: "The bot is working now."))
            + " " + String(localized: "Deleting it stops the work. You can bring it back for 30 days in Settings › Backup & Storage › Deleted.")
    }
}

private struct RenameDialog: ViewModifier {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var name = ""

    func body(content: Content) -> some View {
        content
            .alert("Rename", isPresented: Binding(get: { app.renamingChat != nil }, set: { if !$0 { app.renamingChat = nil } }), presenting: store.chat(app.renamingChat)) { chat in
                TextField("Name", text: $name)
                Button("Cancel", role: .cancel) {}
                Button("Save") { app.rename(chat, to: name) }
            }
            .onChange(of: app.renamingChat) { _, id in if let chat = store.chat(id) { name = chat.name } }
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
            .sheet(item: $app.sharingBot) { b in ShareBotSheet(botId: b.id).environment(store).environment(app) }
            .sheet(item: $app.importingBot) { p in ImportBotSheet(pick: p).environment(store).environment(app) }
            .sheet(item: $app.exportingChat) { c in ExportChatSheet(chat: c).environment(store) }
            .sheet(item: $app.shownSkill) { s in SkillDetail(name: s.name).environment(store).environment(app) }
            .confirmsDelete($app.confirmingDelete, wholeWindow: true)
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
            .renameDialog()
            #endif
    }

    private var sectionTitle: String {
        if case .rename = app.namingSection { String(localized: "Rename Section") } else { String(localized: "New Section") }
    }

    private func save(_ naming: SectionNaming) {
        let name = name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty else { return }
        switch naming {
        case .new(let chatId): app.store?.attempt { try await $0.addSection(name: name, chatIds: chatId.map { [$0] } ?? []) }
        case .rename(let s): app.store?.attempt { try await $0.updateSection(s.id, name: name) }
        }
    }
}

/// The offered times as rows, and a date and time of one's own.
struct SnoozeSheet: View {
    var target: SnoozeTarget
    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @State private var date = SnoozeChoice.tomorrow.date() ?? Date().addingTimeInterval(86400)

    var body: some View {
        SheetScaffold(String(localized: "Snooze"), size: CGSize(width: 400, height: 420),
                      confirm: SheetConfirm(String(localized: "Snooze"), disabled: date <= Date()) { pick(date) }) {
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
                    Text("The note leaves the inbox and comes back unread.").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                }
            }
            .formStyle(.grouped)
        }
        #if os(iOS)
        .acornPartSheet([.fraction(0.62), .large])
        #endif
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
        SheetScaffold(String(localized: "Duplicate \(bot?.name ?? String(localized: "Bot"))"), size: CGSize(width: 440, height: 290),
                      confirm: SheetConfirm(working ? String(localized: "Duplicating…") : String(localized: "Duplicate"), disabled: working || trimmed.isEmpty, action: duplicate)) {
            Form {
                Section {
                    TextField("Name", text: $name).accessibilityIdentifier("duplicate.name")
                    Toggle("Copy its memory", isOn: $memory).tint(AcornColor.moss).accessibilityIdentifier("duplicate.memory")
                } footer: {
                    Text("The copy gets the brain, instructions, permissions, rules and connections. Chat, files, routines and Apple data stay with \(bot?.name ?? String(localized: "the bot")).")
                        .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                }
                if let error { Section { ErrorMessageView(error) } }
            }
            .formStyle(.grouped)
        }
        .onAppear { if name.isEmpty, let bot { name = String(localized: "\(bot.name) copy") } }
        #if os(iOS)
        .acornPartSheet()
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

/// The right end of a row's first line: the time of the last news, or the
/// row's ⌘ number.
struct ChatRowTime: View {
    var at: Date?
    var number: Int?

    var body: some View {
        if let number {
            Text("⌘\(number)").monospacedDigit().accessibilityHidden(true)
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
        .accessibilityLabel(folded ? "\(title), folded\(news)" : "\(title), open")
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
        case .section, .hidden: true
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
        case .hidden: "\(part.title) (\(part.entries.count))"
        default: part.title
        }
    }

    private var waits: Bool { !store.chatsWithApprovals.isDisjoint(with: part.entries.map(\.id)) }
    private var unread: Int { part.entries.reduce(0) { $0 + $1.unreadCount } }
    private var accessibilityNews: String {
        guard part.folded else { return "" }
        return waits ? String(localized: ", an approval waits") : unread > 0 ? String(localized: ", \(unread) unread") : ""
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
        Motion.toggle(opening: part.folded) {
            switch part.kind {
            case .section(let id): app.store?.attempt { try await $0.updateSection(id, folded: !part.folded) }
            case .hidden: app.chatPrefs.showsHidden.toggle()
            case .pinned, .rest: break
            }
        }
    }

    @ViewBuilder private func menu(_ s: ChatSection) -> some View {
        let sections = store.chatList.sections
        let i = sections.firstIndex(of: s) ?? 0
        Button("Rename…", systemImage: "pencil") { app.namingSection = .rename(s) }
        Button("Move Up", systemImage: "arrow.up") { app.store?.attempt { try await $0.updateSection(s.id, index: i - 1) } }.disabled(i == 0)
        Button("Move Down", systemImage: "arrow.down") { app.store?.attempt { try await $0.updateSection(s.id, index: i + 1) } }.disabled(i >= sections.count - 1)
        Divider()
        // The bots in it go back to the list: nothing is lost, so nothing is asked.
        Button("Remove Section", systemImage: "folder.badge.minus") { app.store?.attempt { try await $0.deleteSection(s.id) } }
    }
}

/// A part with nothing in it.
struct ChatPartNote: View {
    var part: ChatLayout.Part
    @Environment(AppModel.self) private var app

    /// Short: a row of the Mac sidebar has one line.
    private static let emptySection: String = {
        #if os(macOS)
        String(localized: "Right-click a bot to move it here")
        #else
        String(localized: "Touch and hold a bot to move it here")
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
