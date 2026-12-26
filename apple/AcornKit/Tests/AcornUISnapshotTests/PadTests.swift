import AcornFixtures
import AcornKit
import SwiftUI
import Testing
@testable import AcornUI

#if os(iOS)
/// The iPad's window changes between a sidebar and the iPhone's tabs.
@Suite("iPad navigation")
struct PadNavigationTests {
    private func app() async -> AppModel { await Stage.app() }

    @Test func aChatStaysOpenBothWays() async {
        let app = await app()
        app.open(chat: "bot_pip")
        app.setWide(true)
        #expect(app.selection == .bot("bot_pip") && app.chatOnScreen == "bot_pip")
        app.selection = .bot("bot_scout")
        app.setWide(false)
        #expect(app.phoneTab == .bots && app.phonePath == [.chat("bot_scout")] && !app.botListOnScreen)
    }

    @Test func aTaskStaysOpenBothWays() async {
        let app = await app()
        app.phoneTab = .bots
        app.phonePath = [.chat("bot_pip"), .task("t1")]
        app.setWide(true)
        #expect(app.selection == .bot("bot_pip") && app.openTask == "t1")
        app.setWide(false)
        #expect(app.phonePath == [.chat("bot_pip"), .task("t1")])
    }

    @Test func aLibraryPageStaysOpenBothWays() async {
        let app = await app()
        app.setWide(true)
        app.selection = .library(.files)
        app.setWide(false)
        #expect(app.phoneTab == .library && app.phoneLibraryPath.count == 1 && app.phoneLibraryPage == .library(.files))
        app.setWide(true)
        #expect(app.selection == .library(.files))
    }

    @Test func settingsStayOpenAtTheirPage() async {
        let app = await app()
        app.phoneTab = .settings
        app.phoneSettingsPath = [.appearance]
        app.setWide(true)
        #expect(app.showsPadSettings && app.phoneSettingsPath == [.appearance])
        app.setWide(false)
        #expect(!app.showsPadSettings && app.phoneTab == .settings && app.phoneSettingsPath == [.appearance])
    }

    @Test func keysWorkWithTabsToo() async {
        let app = await app()
        app.phoneTab = .bots
        app.phonePath = []
        app.performFromMenu(.routines)
        #expect(app.phoneTab == .library && app.phoneLibraryPage == .library(.routines))
        app.phoneTab = .bots
        app.phonePath = [.chat("bot_pip")]
        app.performFromMenu(.nextBot)
        #expect(app.phonePath.count == 1 && app.phonePath != [.chat("bot_pip")] && app.phoneTab == .bots)
        app.phonePath = []
        let before = app.composerFocusToken
        app.performFromMenu(.focusMessage) // no chat is open
        #expect(app.composerFocusToken == before)
    }

    @Test func detailsNeedRoom() async {
        let app = await app()
        app.setWide(true)
        app.selection = .bot("bot_pip")
        app.panelFits = true
        let shown = app.showsSidePanel
        app.perform(.details)
        #expect(app.showsSidePanel == !shown && app.infoToken == 0)
        app.panelFits = false
        app.perform(.details)
        #expect(app.infoToken == 1)
    }
}
#endif
