import AcornKit
import SwiftUI

struct BotMenuLabel: View {
    var bot: Bot

    var body: some View {
        Label { Text(bot.name) } icon: { MenuAvatar.picture(of: bot.avatar) }
    }
}

@MainActor enum MenuAvatar {
    static let side: CGFloat = 18
    private static let mostKept = 100
    private static var kept: [Avatar: Image] = [:]

    static func picture(of avatar: Avatar) -> Image? {
        if let image = kept[avatar] { return image }
        guard let image = draw(avatar) else { return nil }
        if kept.count >= mostKept { kept.removeAll() }
        kept[avatar] = image
        return image
    }

    private static func draw(_ avatar: Avatar) -> Image? {
        let renderer = ImageRenderer(content: BlobView(avatar: avatar, animated: false).frame(width: side, height: side))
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
