import AcornKit
import SwiftUI
#if os(macOS)
import UniformTypeIdentifiers
#endif

/// The pinned chats as tiles, as many beside each other as there is room for.
struct PinGrid: View {
    var entries: [ChatEntry]
    #if os(macOS)
    /// The rows' ⌘ numbers, while ⌘ is held.
    var numbers: [String: Int] = [:]
    /// How many tiles are in a row, for the arrow keys.
    @Binding var columns: Int
    #endif
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store

    #if os(macOS)
    static let spacing: CGFloat = 4
    private static var tile: CGFloat { textScaled(62) }
    #else
    static let spacing: CGFloat = 8
    private static let tile: CGFloat = 96
    #endif

    /// What an adaptive grid makes of this width.
    static func columns(in width: CGFloat, tile: CGFloat, spacing: CGFloat) -> Int {
        max(1, Int((width + spacing) / (tile + spacing)))
    }

    var body: some View {
        LazyVGrid(columns: [GridItem(.adaptive(minimum: Self.tile), spacing: Self.spacing, alignment: .top)], spacing: Self.spacing) {
            ForEach(entries) { tile($0) }
        }
        #if os(macOS)
        .onGeometryChange(for: Int.self) { Self.columns(in: $0.size.width, tile: Self.tile, spacing: Self.spacing) } action: { columns = $0 }
        #endif
    }

    #if os(macOS)
    @ViewBuilder private func tile(_ entry: ChatEntry) -> some View {
        let selected = app.selection == entry.sidebarItem
        if app.renamingChat == entry.id {
            ChatRenameTile(entry: entry)
        } else {
            // No `Button`: that one keeps the mouse, and the tile could not be dragged.
            ChatRow(entry: entry, layout: .tile, showsUnread: !selected || store.keepsUnread(thread: entry.threadId), isSelected: selected, number: numbers[entry.id])
                .background(selected ? AcornColor.hairlineStrong : .clear, in: RoundedRectangle(cornerRadius: Radius.m, style: .continuous))
                .opens(inset: 0) { app.selection = entry.sidebarItem }
                .accessibilityAddTraits(selected ? [.isButton, .isSelected] : .isButton)
                .accessibilityAction { app.selection = entry.sidebarItem }
                .help(store.preview(of: entry))
                .contextMenu { ChatMenuItems(chat: entry) }
                .modifier(PinDrag(entry: entry, shown: entries.map(\.id)))
        }
    }
    #else
    private func tile(_ entry: ChatEntry) -> some View {
        let isOpen = app.isWide && app.selection == entry.sidebarItem
        return Button { app.open(chat: entry.id) } label: {
            ChatRow(entry: entry, layout: .tile, showsUnread: !isOpen || store.keepsUnread(thread: entry.threadId))
                .background(isOpen ? AcornColor.accentSoft : .clear, in: RoundedRectangle(cornerRadius: Radius.l, style: .continuous))
        }
        .buttonStyle(.acornTile(Radius.l))
        .accessibilityAddTraits(isOpen ? .isSelected : [])
        .contentShape(.contextMenuPreview, RoundedRectangle(cornerRadius: Radius.l, style: .continuous))
        .contextMenu { ChatMenuItems(chat: entry) }
    }
    #endif
}

/// The arrow keys among the tiles, and between them and the rows above and
/// below: the list itself knows only its rows.
struct PinSteps {
    enum Key { case up, down, left, right }
    var above: SidebarItem
    var pins: [SidebarItem]
    /// The first row under the tiles.
    var below: SidebarItem?
    var columns: Int

    /// Where the key leads, or nil: that is not a matter of the tiles.
    func step(_ key: Key, from item: SidebarItem?) -> SidebarItem? {
        guard let item, let last = pins.indices.last else { return nil }
        let columns = max(1, columns), lastRow = last / columns
        guard let i = pins.firstIndex(of: item) else {
            if key == .down, item == above { return pins[0] }
            if key == .up, item == below { return pins[lastRow * columns] }
            return nil
        }
        switch key {
        case .left: return i > 0 ? pins[i - 1] : nil
        case .right: return i < last ? pins[i + 1] : nil
        case .up: return i >= columns ? pins[i - columns] : above
        case .down: return i / columns < lastRow ? pins[min(i + columns, last)] : below
        }
    }
}

#if os(macOS)
/// A pinned chat on its way to another place. Anywhere else it is its name.
struct DraggedChat: Codable, Transferable {
    var id: String
    var name: String

    static var transferRepresentation: some TransferRepresentation {
        CodableRepresentation(contentType: UTType(exportedAs: "app.acorn.chat"))
        ProxyRepresentation(exporting: \.name)
    }
}

/// A tile that is dropped on another one takes its place.
private struct PinDrag: ViewModifier {
    var entry: ChatEntry
    var shown: [String]
    @State private var isTarget = false
    @Environment(AppModel.self) private var app

    func body(content: Content) -> some View {
        content
            .acornOutline(radius: Radius.m, stroke: isTarget ? AcornColor.accent : .clear)
            .draggable(DraggedChat(id: entry.id, name: entry.name)) {
                switch entry {
                case .bot(let bot): BotAvatar(bot: bot, size: 40)
                case .group(let group): GroupAvatar(group: group, size: 40)
                }
            }
            .dropDestination(for: DraggedChat.self) { items, _ in
                guard let id = items.first?.id, let from = shown.firstIndex(of: id), let to = shown.firstIndex(of: entry.id), from != to else { return false }
                withAnimation(Motion.standard) { app.movePins(shown: shown, from: IndexSet(integer: from), to: from < to ? to + 1 : to) }
                return true
            } isTargeted: { isTarget = $0 }
    }
}
#endif
