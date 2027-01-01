#if os(macOS)
import AcornFixtures
import AppKit
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI

@MainActor
@Observable
private final class QuietVoice: LiveVoice {
    var isMuted = false
    var hasStopped = false
    private(set) var stops = 0
    func stop() { stops += 1 }
}

@MainActor
@Suite("A call in its own window", .serialized)
struct CallDeskTests {
    private let voice = QuietVoice()

    private func app() async -> AppModel {
        let app = await Steady.app()
        app.calls = CallDesk(present: { _ in })
        return app
    }

    private func call(_ bot: Bot, _ app: AppModel, _ voice: QuietVoice) {
        app.calls.start(bot) { attach, _ in
            attach(voice)
            return Color.black
        }
    }

    private func composer(_ handle: String, _ app: AppModel) throws -> ComposerModel {
        let store = try #require(app.store), bot = try #require(store.bot(handle))
        return ComposerModel(.init(bot: bot, kind: .chat, hasVoiceMode: true, sendKey: .return, suggests: false),
                             focus: ThreadFocus(), store: store, app: app)
    }

    private func twoBots(_ app: AppModel) throws -> (Bot, Bot) {
        let bots = try #require(app.store).bots
        try #require(bots.count > 1)
        return (bots[0], bots[1])
    }

    @Test func theCallStaysWhileTheMainWindowGoesElsewhere() async throws {
        let app = await app(), (first, second) = try twoBots(app)
        call(first, app, voice)
        let panel = try #require(app.calls.panel)
        #expect(panel.title == "Call with \(first.name)")
        #expect(panel.sheetParent == nil && panel.parent == nil)
        for place in [SidebarItem.bot(second.id), .inbox, .library(.files)] {
            app.selection = place
            #expect(app.selection == place)
            #expect(app.botOnCall?.id == first.id && app.calls.panel === panel && voice.stops == 0)
        }
    }

    @Test func theCallWindowStaysOnTopAndDoesNotTakeTheMainWindowsPlace() {
        let panel = CallPanel(botName: "Pip")
        #expect(panel.level == .floating && !panel.hidesOnDeactivate && !panel.canBecomeMain && panel.canBecomeKey)
        #expect(panel.styleMask.isSuperset(of: [.closable, .miniaturizable, .resizable, .nonactivatingPanel]))
        #expect(panel.collectionBehavior.contains(.fullScreenAuxiliary))
    }

    @Test func closingTheWindowEndsTheCall() async throws {
        let app = await app(), (first, _) = try twoBots(app)
        call(first, app, voice)
        try #require(app.calls.panel).close()
        #expect(app.calls.current == nil && app.calls.panel == nil && voice.stops == 1)
    }

    @Test func hangingUpClosesTheWindowOnce() async throws {
        let app = await app(), (first, _) = try twoBots(app)
        var hangUp: () -> Void = {}
        app.calls.start(first) { attach, end in
            attach(voice)
            hangUp = end
            return Color.black
        }
        hangUp()
        hangUp()
        #expect(app.botOnCall == nil && app.calls.panel == nil && voice.stops == 1)
    }

    @Test func theEndOfAnOldCallLeavesTheNewOneAlone() async throws {
        let app = await app(), (first, second) = try twoBots(app), next = QuietVoice(), late = QuietVoice()
        var hangUpFirst: () -> Void = {}, attachFirst: (any LiveVoice) -> Void = { _ in }
        app.calls.start(first) { attach, end in
            attach(voice)
            hangUpFirst = end
            attachFirst = attach
            return Color.black
        }
        call(second, app, next)
        #expect(voice.stops == 1)
        hangUpFirst()
        attachFirst(late)
        #expect(app.botOnCall?.id == second.id && next.stops == 0 && late.stops == 1)
    }

    @Test func aCallToAnotherBotAsksFirst() async throws {
        let app = await app(), (first, second) = try twoBots(app)
        call(first, app, voice)
        let same = try composer(first.id, app), other = try composer(second.id, app)
        same.callIfPossible()
        #expect(!same.asksToSwitchCall)
        other.callIfPossible()
        #expect(other.asksToSwitchCall && app.botOnCall?.id == first.id && voice.stops == 0)
        other.endOtherCallAndStart()
        #expect(app.botOnCall == nil && voice.stops == 1)
    }

    @Test func aCallThatStoppedDoesNotAsk() async throws {
        let app = await app(), (first, second) = try twoBots(app)
        call(first, app, voice)
        voice.hasStopped = true
        #expect(!app.hasLiveCall)
        let other = try composer(second.id, app)
        other.callIfPossible()
        #expect(!other.asksToSwitchCall && app.botOnCall == nil)
    }

    @Test func aSecondClickKeepsTheCall() async throws {
        let app = await app(), (first, _) = try twoBots(app), again = QuietVoice()
        var shown: [CallPanel] = []
        app.calls = CallDesk { shown.append($0) }
        call(first, app, voice)
        call(first, app, again)
        try composer(first.id, app).callIfPossible()
        #expect(app.perform(.voice))
        let panel = try #require(app.calls.panel)
        #expect(shown.count == 4 && shown.allSatisfy { $0 === panel } && voice.stops == 0)
        app.calls.toggleMute()
        #expect(voice.isMuted && !again.isMuted)
    }

    @Test func theShortcutShowsTheCallFromEveryPage() async throws {
        let app = await app(), (first, _) = try twoBots(app)
        app.selection = .inbox
        #expect(!app.canPerform(.voice))
        call(first, app, voice)
        #expect(app.canPerform(.voice))
        let menu = MenuState(app: app)
        #expect(menu.enabled.contains(.voice) && menu.title(.voice) == "Show Call")
        app.calls.end()
        #expect(MenuState(app: app).title(.voice) == AppAction.voice.title)
    }

    @Test func muteWorksFromTheMainWindow() async throws {
        let app = await app(), (first, _) = try twoBots(app)
        call(first, app, voice)
        app.calls.toggleMute()
        #expect(voice.isMuted && app.calls.current?.isMuted == true)
        app.calls.toggleMute()
        #expect(!voice.isMuted)
        voice.hasStopped = true
        app.calls.toggleMute()
        #expect(!voice.isMuted && app.calls.current?.hasStopped == true)
    }

    @Test func dictationMutesTheCallAndSaysSo() async throws {
        let app = await app(), (first, _) = try twoBots(app)
        app.muteCallForOtherSound()
        #expect(app.notice == nil)
        call(first, app, voice)
        app.muteCallForOtherSound()
        #expect(voice.isMuted && app.notice?.text == "Muted your call with \(first.name)")
    }

    @Test func aBotOrServerThatGoesEndsItsCall() async throws {
        let app = await app(), (first, second) = try twoBots(app)
        call(first, app, voice)
        app.botsChanged(from: [first.id, second.id], to: [first.id])
        #expect(voice.stops == 0)
        app.botsChanged(from: [first.id], to: [second.id])
        #expect(app.botOnCall == nil && voice.stops == 1)
        call(first, app, voice)
        app.show(demo: nil)
        #expect(app.botOnCall == nil && voice.stops == 2)
    }

    @Test func theWindowKeepsItsMinimumOnceItShows() async throws {
        let panel = CallPanel(botName: "Pip")
        defer { panel.close() }
        panel.show(GeometryReader { _ in Color.black }.ignoresSafeArea())
        panel.orderUnseen()
        try await Task.sleep(for: .milliseconds(400))
        #expect(panel.contentMinSize == CallPanel.smallest)
        let host = try #require(panel.contentView?.subviews.first)
        #expect(host.safeAreaInsets.top == panel.frame.height - panel.contentLayoutRect.height && host.safeAreaInsets.top > 0)
        panel.setContentSize(CGSize(width: 420, height: 640))
        panel.contentView?.layoutSubtreeIfNeeded()
        #expect(host.frame.size == CGSize(width: 420, height: 640))
    }

    @Test func aSavedSizeBelowTheMinimumIsNotUsedAgain() {
        #expect(!CallPanel.isLargeEnough(CGSize(width: 118, height: 301)))
        #expect(!CallPanel.isLargeEnough(CGSize(width: 340, height: 301)))
        #expect(CallPanel.isLargeEnough(CallPanel.smallest) && CallPanel.isLargeEnough(CallPanel.size))
    }

    @Test func theWindowIsAlwaysWithinReach() {
        let screen = NSRect(x: 0, y: 0, width: 1440, height: 870), second = NSRect(x: 1440, y: 0, width: 1920, height: 1080)
        let start = CallPanel.firstFrame(in: screen)
        #expect(start == NSRect(x: 1040, y: 270, width: 380, height: 580))
        #expect(CallPanel.firstFrame(in: NSRect(x: 0, y: 0, width: 900, height: 500)).height == 460)
        let beside = start.offsetBy(dx: 1000, dy: 0)
        #expect(CallPanel.canBeReached(start, on: [screen]))
        #expect(CallPanel.canBeReached(beside, on: [screen, second]))
        #expect(!CallPanel.canBeReached(beside, on: [screen]))
        #expect(!CallPanel.canBeReached(start.offsetBy(dx: 0, dy: 400), on: [screen]))
    }
}
#endif
