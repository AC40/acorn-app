#if os(macOS)
import SwiftUI

/// The bots and groups in the Mac sidebar: pins as tiles, sections, the rest, and
/// the fold for hidden ones.
struct SidebarChats: View {
    @Binding var pinColumns: Int
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store

    var body: some View {
        let layout = app.chatLayout
        let numbers = app.showsChatNumbers ? Dictionary(uniqueKeysWithValues: layout.visible.prefix(9).enumerated().map { ($1.id, $0 + 1) }) : [:]
        // An empty rest says nothing when other parts have rows.
        let parts = layout.parts.filter { $0.kind != .rest || !$0.entries.isEmpty || layout.parts.count == 1 || app.chatPrefs.unreadOnly }
        ForEach(parts) { part in
            Section {
                if part.kind == .rest, store.bots.isEmpty, !store.hasLoaded {
                    SkeletonRows(count: 3).listRowInsets(EdgeInsets())
                }
                if part.kind == .pinned {
                    PinGrid(entries: part.visible, numbers: numbers, columns: $pinColumns)
                        .selectionDisabled()
                } else {
                    ForEach(part.visible) { row($0, numbers) }
                }
                ChatPartNote(part: part)
            } header: {
                HStack(spacing: 2) {
                    ChatPartHeader(part: part)
                    Spacer()
                    if part.id == parts.first?.id { listButtons }
                }
                .padding(.trailing, 4)
            }
        }
    }

    @ViewBuilder private func row(_ entry: ChatEntry, _ numbers: [String: Int]) -> some View {
        let item = entry.sidebarItem
        let selected = app.selection == item
        if app.renamingChat == entry.id {
            ChatRenameRow(entry: entry).tag(item)
        } else {
            ChatRow(entry: entry, layout: .sidebar, showsUnread: !selected || store.keepsUnread(thread: entry.threadId), isSelected: selected, number: numbers[entry.id])
                .tag(item)
                .contextMenu { ChatMenuItems(chat: entry) }
        }
    }

    /// Unread only, and new. On the first title of the list.
    @ViewBuilder private var listButtons: some View {
        let on = app.chatPrefs.unreadOnly
        Button { app.perform(.unreadOnly) } label: {
            Image(systemName: on ? "line.3.horizontal.decrease.circle.fill" : "line.3.horizontal.decrease")
                .font(.system(size: 11, weight: .semibold))
                .frame(width: 20, height: 18).contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .foregroundStyle(on ? AcornColor.accent : AcornColor.inkSecondary)
        .help(AppAction.unreadOnly.hint(on ? String(localized: "Show all") : String(localized: "Show unread only")))
        .accessibilityLabel("Unread only")
        .accessibilityAddTraits(on ? .isSelected : [])
        .accessibilityIdentifier("sidebar.unread")
        Menu {
            if store.maySetUp {
                Button("New Bot…", systemImage: "plus") { app.showsNewBot = true }
                Button("New Group…", systemImage: "person.2") { app.showsNewGroup = true }
                    .disabled(store.bots.count < BotGroup.minMembers)
            }
            if store.maySetUp { Divider() }
            Button("New Section…", systemImage: "folder.badge.plus") { app.namingSection = .new(chatId: nil) }
        } label: {
            Image(systemName: "plus").font(.system(size: 11, weight: .semibold))
                .frame(width: 18, height: 18).contentShape(Rectangle())
        }
        .menuStyle(.button)
        .menuIndicator(.hidden)
        .buttonStyle(.plain)
        .fixedSize()
        .foregroundStyle(AcornColor.inkSecondary)
        .help("New bot, group or section")
        .accessibilityLabel("New bot, group or section")
        .accessibilityIdentifier("sidebar.new")
    }
}

/// The row while its name is typed: ↩ saves, esc leaves it as it was.
private struct ChatRenameRow: View {
    var entry: ChatEntry

    var body: some View {
        HStack(spacing: 9) {
            switch entry {
            case .bot(let bot): BotAvatar(bot: bot, size: 30, showsStatus: false)
            case .group(let group): GroupAvatar(group: group, size: 30, showsStatus: false)
            }
            ChatRenameField(entry: entry, font: .acornBody.weight(.semibold))
        }
        // As high as the row it stands for, so the others stay where they are.
        .frame(minHeight: textScaled(34.5))
        .padding(.vertical, 3)
    }
}

/// The tile of a pin while its name is typed.
struct ChatRenameTile: View {
    var entry: ChatEntry

    var body: some View {
        VStack(spacing: 2) {
            switch entry {
            case .bot(let bot): BotAvatar(bot: bot, size: textScaled(40))
            case .group(let group): GroupAvatar(group: group, size: textScaled(40))
            }
            ChatRenameField(entry: entry, font: .acornCaption.weight(.medium)).multilineTextAlignment(.center)
        }
        .padding(.top, 8)
    }
}

private struct ChatRenameField: View {
    var entry: ChatEntry
    var font: Font
    @Environment(AppModel.self) private var app
    @State private var name = ""
    @State private var done = false
    @FocusState private var focused: Bool

    var body: some View {
        TextField("Name", text: $name)
            .textFieldStyle(.plain).font(font).foregroundStyle(AcornColor.ink)
            .padding(.horizontal, 6).padding(.vertical, 4)
            .acornSurface(radius: Radius.s, stroke: AcornColor.accent)
            .focused($focused)
            .onSubmit { finish(save: true) }
            .onExitCommand { finish(save: false) }
            .accessibilityIdentifier("sidebar.rename")
            .onAppear {
                name = entry.name
                // The list gives the keyboard away a moment after the menu closes.
                DispatchQueue.main.asyncAfter(deadline: .now() + 0.05) { focused = true }
            }
            .onChange(of: focused) { was, now in if was, !now { finish(save: true) } }
    }

    private func finish(save: Bool) {
        guard !done else { return }
        done = true
        if save { app.rename(entry, to: name) } else { app.renamingChat = nil }
        if app.currentChat != nil { app.composerFocusToken += 1 }
    }
}
#endif
