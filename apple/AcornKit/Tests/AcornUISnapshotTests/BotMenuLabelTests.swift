#if os(macOS)
import AcornKit
import AppKit
import SwiftUI
import Testing
@testable import AcornUI

@MainActor @Suite("Bots in menus") struct BotMenuLabelTests {
    @Test func everyBotHasItsAvatarInColor() async throws {
        let bots = await Stage.app().store!.bots
        try #require(bots.count > 1)
        let menu = NSHostingMenu(rootView: ForEach(bots) { bot in Button {} label: { BotMenuLabel(bot: bot) } })
        menu.update()
        #expect(menu.items.map(\.title) == bots.map(\.name))
        for item in menu.items {
            let picture = try #require(item.image, "\(item.title) has no picture")
            #expect(!picture.isTemplate)
            let drawn = try #require(picture.cgImage(forProposedRect: nil, context: nil, hints: nil))
            #expect(!Snapshot.isBlank(drawn), "\(item.title) has an empty picture")
        }
    }
}
#endif
