import AcornKit
import SwiftUI

struct BotMenuLabel: View {
    var bot: Bot

    var body: some View {
        Label { Text(bot.name) } icon: { MenuAvatar.picture(of: bot.avatar) }
    }
}

struct ChatMenuLabel: View {
    var chat: ChatEntry
    @Environment(AcornStore.self) private var store

    var body: some View {
        Text(chat.name)
        if let mark = store.mark(of: chat) { Text(mark) }
        switch chat {
        case .bot(let bot): MenuAvatar.picture(of: bot.avatar)
        case .group(let group): MenuAvatar.picture(of: group, store: store)
        }
    }
}

@MainActor enum MenuAvatar {
    static let side: CGFloat = 18
    private static let mostKept = 100
    private static var kept: [[Avatar]: Image] = [:]

    static func picture(of avatar: Avatar) -> Image? {
        picture(for: [avatar]) { BlobView(avatar: avatar, animated: false).frame(width: side, height: side) }
    }

    static func picture(of group: BotGroup, store: AcornStore) -> Image? {
        var calm = group
        calm.status = .init(state: .idle)
        return picture(for: store.members(of: group).prefix(3).map(\.avatar)) {
            GroupAvatar(group: calm, size: side, animated: false).environment(store)
        }
    }

    private static func picture(for avatars: [Avatar], @ViewBuilder _ face: () -> some View) -> Image? {
        if let image = kept[avatars] { return image }
        guard let image = draw(face()) else { return nil }
        if kept.count >= mostKept { kept.removeAll() }
        kept[avatars] = image
        return image
    }

    private static func draw(_ face: some View) -> Image? {
        let renderer = ImageRenderer(content: face)
        renderer.scale = 3
        #if os(macOS)
        guard let picture = renderer.nsImage else { return nil }
        picture.isTemplate = false
        return Image(nsImage: picture).renderingMode(.original)
        #else
        return renderer.uiImage.map { Image(uiImage: $0).renderingMode(.original) }
        #endif
    }
}
