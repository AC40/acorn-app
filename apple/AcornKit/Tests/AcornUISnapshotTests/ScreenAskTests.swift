#if os(macOS)
import AcornFixtures
import AppKit
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI

@Suite("Ask about the screen")
@MainActor
struct ScreenAskTests {
    private let second = CGRect(x: 1512, y: -98, width: 1920, height: 1080)

    private func picture(_ size: CGSize, red: CGRect? = nil) throws -> CGImage {
        let c = try #require(CGContext(data: nil, width: Int(size.width), height: Int(size.height), bitsPerComponent: 8, bytesPerRow: 0,
                                       space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue))
        c.setFillColor(CGColor(red: 0, green: 0, blue: 1, alpha: 1))
        c.fill(CGRect(origin: .zero, size: size))
        if let red {
            c.setFillColor(CGColor(red: 1, green: 0, blue: 0, alpha: 1))
            c.fill(CGRect(x: red.minX, y: size.height - red.maxY, width: red.width, height: red.height))
        }
        return try #require(c.makeImage())
    }

    private func screen(_ bounds: CGRect, scale: CGFloat = 1, windows: [ScreenWindow] = [], red: CGRect? = nil) throws -> FrozenScreen {
        FrozenScreen(image: try picture(CGSize(width: bounds.width * scale, height: bounds.height * scale), red: red), bounds: bounds, windows: windows)
    }

    private func isAllRed(_ image: CGImage) throws -> Bool {
        let rep = NSBitmapImageRep(cgImage: image)
        return [(0, 0), (image.width - 1, 0), (0, image.height - 1), (image.width - 1, image.height - 1)].allSatisfy { x, y in
            guard let c = rep.colorAt(x: x, y: y) else { return false }
            return c.redComponent > 0.9 && c.blueComponent < 0.1
        }
    }

    @Test(arguments: [1.0, 1.5, 2.0]) func theCutIsExactlyTheArea(_ scale: CGFloat) throws {
        let area = CGRect(x: 1612, y: 102, width: 300, height: 200)
        let red = CGRect(x: 100 * scale, y: 200 * scale, width: 300 * scale, height: 200 * scale)
        let s = try screen(second, scale: scale, red: red)
        #expect(s.pixels(of: area) == red)
        let cut = try #require(s.cut(area))
        #expect(cut.width == Int(300 * scale) && cut.height == Int(200 * scale))
        #expect(try isAllRed(cut))
    }

    @Test func aCutNeverLeavesTheDisplay() throws {
        let s = try screen(second, scale: 2)
        #expect(s.pixels(of: second) == CGRect(x: 0, y: 0, width: 3840, height: 2160))
        #expect(s.pixels(of: second.insetBy(dx: -50, dy: -50)) == CGRect(x: 0, y: 0, width: 3840, height: 2160))
        #expect(s.cut(CGRect(x: 0, y: 0, width: 100, height: 100)) == nil)
    }

    @Test func aDragGoesInEveryDirectionAndStaysOnTheDisplay() throws {
        let s = try screen(second), area = CGRect(x: 1600, y: 0, width: 200, height: 100)
        #expect(s.area(from: CGPoint(x: 1600, y: 0), to: CGPoint(x: 1800, y: 100)) == area)
        #expect(s.area(from: CGPoint(x: 1800, y: 100), to: CGPoint(x: 1600, y: 0)) == area)
        #expect(s.area(from: CGPoint(x: 1600, y: 0), to: CGPoint(x: 100, y: 50)) == CGRect(x: 1512, y: 0, width: 88, height: 50))
        #expect(s.area(from: CGPoint(x: 1600, y: 0), to: CGPoint(x: 1800, y: 1)) == nil)
    }

    private func entry(_ id: Int, _ frame: CGRect, layer: Int = 0, alpha: Double = 1, pid: Int = 7) -> [String: Any] {
        [kCGWindowNumber as String: id as NSNumber, kCGWindowLayer as String: layer as NSNumber, kCGWindowAlpha as String: alpha as NSNumber, kCGWindowOwnerPID as String: pid as NSNumber,
         kCGWindowBounds as String: frame.dictionaryRepresentation]
    }

    @Test func theWindowsOfThisDisplayAreFoundFrontFirst() {
        let front = CGRect(x: 1600, y: 100, width: 400, height: 300), back = CGRect(x: 1400, y: 0, width: 900, height: 900)
        let windows = ScreenWindow.list([
            entry(1, front, layer: 3, pid: 1), entry(2, front, pid: 8), entry(3, back, pid: 9),
            entry(4, CGRect(x: 0, y: 0, width: 800, height: 600)), entry(5, second, layer: 25), entry(6, second, alpha: 0), entry(7, second, layer: -20),
            entry(8, CGRect(x: 1700, y: 200, width: 10, height: 10)), entry(9, second, layer: 20),
        ], on: second, without: [1])
        #expect(windows == [ScreenWindow(pid: 8, frame: front), ScreenWindow(pid: 9, frame: CGRect(x: 1512, y: 0, width: 788, height: 900))])
    }

    @Test func aFullScreenAppIsOneWindow() throws {
        let s = try screen(second, windows: ScreenWindow.list([entry(1, second)], on: second, without: []))
        #expect(s.window(at: CGPoint(x: 2000, y: 500))?.frame == second)
    }

    @Test func theInnermostControlWins() {
        let window = CGRect(x: 0, y: 0, width: 800, height: 600), button = CGRect(x: 100, y: 100, width: 80, height: 30), at = CGPoint(x: 110, y: 110)
        func part(_ role: String, _ frame: CGRect) -> ScreenControl.Part { .init(role: role, frame: frame) }
        let text = part(kAXStaticTextRole, CGRect(x: 105, y: 105, width: 60, height: 20))
        #expect(ScreenControl.best(of: [text, part(kAXButtonRole, button), part(kAXGroupRole, window)], at: at, in: window) == button)
        #expect(ScreenControl.best(of: [text, part(kAXGroupRole, button)], at: at, in: window) == text.frame)
        #expect(ScreenControl.best(of: [part(kAXGroupRole, button)], at: at, in: window) == nil)
        #expect(ScreenControl.best(of: [part(kAXButtonRole, button)], at: CGPoint(x: 400, y: 400), in: window) == nil, "what has moved since the freeze is not marked")
        #expect(ScreenControl.best(of: [part(kAXTextAreaRole, CGRect(x: 50, y: 50, width: 5000, height: 5000))], at: at, in: window) == CGRect(x: 50, y: 50, width: 750, height: 550))
        #expect(ScreenControl.best(of: [part(kAXButtonRole, .null)], at: at, in: window) == nil)
    }

    private final class Hand {
        var chosen: [CGRect] = []
        var cancels = 0
    }

    private func choice(_ hand: Hand, control: CGRect? = nil) throws -> ScreenChoice {
        let s = try screen(second, windows: [ScreenWindow(pid: 7, frame: CGRect(x: 1600, y: 100, width: 400, height: 300))])
        let find: ScreenChoice.FindControl = { point, _ in control.flatMap { $0.contains(point) ? $0 : nil } }
        return ScreenChoice(s, findControl: control == nil ? nil : find, onChosen: { hand.chosen.append($0) }, onCancel: { hand.cancels += 1 })
    }

    @Test func aClickTakesWhatIsMarked() throws {
        let hand = Hand(), c = try choice(hand)
        c.move(to: CGPoint(x: 1700, y: 200))
        #expect(c.marked == CGRect(x: 1600, y: 100, width: 400, height: 300))
        c.move(to: CGPoint(x: 3000, y: 900))
        #expect(c.marked == second, "the desktop stands for the whole display")
        c.move(to: CGPoint(x: 100, y: 100))
        #expect(c.marked == nil)
        c.press(at: CGPoint(x: 1700, y: 200))
        c.release(at: CGPoint(x: 1702, y: 201))
        c.cancel()
        c.press(at: CGPoint(x: 3000, y: 900))
        c.release(at: CGPoint(x: 3000, y: 900))
        #expect(hand.chosen == [CGRect(x: 1600, y: 100, width: 400, height: 300)] && hand.cancels == 0)
    }

    @Test func aDragTakesItsArea() throws {
        let hand = Hand(), c = try choice(hand)
        c.press(at: CGPoint(x: 1650, y: 150))
        c.drag(to: CGPoint(x: 2100, y: 500))
        #expect(c.isDragging && c.marked == CGRect(x: 1650, y: 150, width: 450, height: 350))
        c.release(at: CGPoint(x: 2150, y: 550))
        #expect(hand.chosen == [CGRect(x: 1650, y: 150, width: 500, height: 400)])
    }

    @Test func aControlIsMarkedInsideItsWindow() async throws {
        let hand = Hand(), button = CGRect(x: 1650, y: 150, width: 80, height: 30), c = try choice(hand, control: button)
        c.move(to: CGPoint(x: 1660, y: 160))
        try await until("the button is marked") { c.marked == button }
        c.move(to: CGPoint(x: 1900, y: 350))
        try await until("the window is marked again") { c.marked == CGRect(x: 1600, y: 100, width: 400, height: 300) }
    }

    @Test func escapeAndTheRightButtonCancel() throws {
        for key in [true, false] {
            let hand = Hand(), c = try choice(hand), surface = ScreenChoiceSurface(c)
            if key {
                surface.keyDown(with: try #require(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0, windowNumber: 0, context: nil,
                                                                    characters: "\u{1b}", charactersIgnoringModifiers: "\u{1b}", isARepeat: false, keyCode: 53)))
            } else {
                surface.rightMouseDown(with: try #require(NSEvent.mouseEvent(with: .rightMouseDown, location: .zero, modifierFlags: [], timestamp: 0, windowNumber: 0,
                                                                             context: nil, eventNumber: 0, clickCount: 1, pressure: 0)))
            }
            #expect(hand.cancels == 1 && hand.chosen.isEmpty)
        }
    }

    @Test func theWindowStandsBesideTheArea() {
        let visible = NSRect(x: 1512, y: 0, width: 1920, height: 1055)
        func overlap(_ area: NSRect) -> CGFloat {
            let f = QuickPanel.frame(beside: area, in: visible)
            #expect(visible.contains(f), "\(f)")
            let shared = NSRect(x: f.minX, y: f.maxY - QuickPanel.heightWhileWriting, width: f.width, height: QuickPanel.heightWhileWriting).intersection(area)
            return shared.isNull ? 0 : shared.width * shared.height
        }
        #expect(QuickPanel.frame(beside: NSRect(x: 1600, y: 500, width: 300, height: 400), in: visible).minX == 1912)
        #expect(QuickPanel.frame(beside: NSRect(x: 3000, y: 500, width: 300, height: 400), in: visible).maxX == 2988)
        #expect(overlap(NSRect(x: 1512, y: 0, width: 1920, height: 700)) == 0, "above a wide area")
        #expect(overlap(NSRect(x: 1512, y: 800, width: 1920, height: 255)) == 0, "below a wide area")
        #expect(QuickPanel.frame(beside: visible, in: visible) == QuickPanel.frame(in: visible))
    }

    @Test func bothWaysOfCountingMeet() {
        let area = CGRect(x: 1512, y: -98, width: 1920, height: 1080)
        let turned = ScreenPlace.flipped(area, primaryHeight: 982)
        #expect(turned == CGRect(x: 1512, y: 0, width: 1920, height: 1080))
        #expect(ScreenPlace.flipped(turned, primaryHeight: 982) == area)
    }

    @Test func theKeyDoesTheNextStep() {
        func step(choosing: Bool = false, modal: Bool = false, kept: Bool = false, ready: Bool = true, allowed: Bool = true) -> ScreenAsk.Step {
            ScreenAsk.step(isChoosing: choosing, isModal: modal, isKept: kept, isReady: ready, isAllowed: allowed)
        }
        #expect(step() == .freeze && step(allowed: false) == .explain && step(ready: false) == .notReady)
        #expect(step(kept: true) == .reopen && step(kept: true, ready: false) == .reopen, "a kept question comes back also behind the lock")
        #expect(step(modal: true) == .refuse && step(modal: true, kept: true) == .refuse, "nothing covers the screen that a dialog could keep there")
        #expect(step(choosing: true, modal: true) == .cancel, "the key always ends a choice")
    }

    @Test func aQuestionIsForgottenAfterItsTime() async throws {
        let kept = KeptQuestion(for: .milliseconds(80))
        var forgotten = 0
        kept.keep { forgotten += 1 }
        #expect(kept.isKept)
        kept.stop()
        try await Task.sleep(for: .milliseconds(200))
        #expect(!kept.isKept && forgotten == 0)
        kept.keep { forgotten += 1 }
        try await until("it is forgotten") { forgotten == 1 }
        #expect(!kept.isKept)
    }

    private func files(_ store: AcornStore) -> [String] {
        (try? FileManager.default.contentsOfDirectory(atPath: store.outbox.directory.appendingPathComponent("files").path)) ?? []
    }

    @Test func onlyTheAreaIsAttachedAndNothingStaysAfterCancel() async throws {
        let server = QuickServer(), store = await QuickStage.store(server), q = QuickStage.message(), png = try QuickStage.picture()
        q.attach(picture: png, in: store)
        q.text = "What is this?"
        q.attachOnly(in: store) { png }
        try await until("the area is there") { q.attached.reading == 0 }
        #expect(q.attached.list.count == 1 && q.attached.list.first?.name.hasPrefix("Screenshot ") == true && q.text == "What is this?" && files(store).count == 1)
        #expect(q.hasSomethingToKeep && server.uploads == 0)
        q.discard()
        #expect(!q.hasSomethingToKeep && q.text.isEmpty && files(store).isEmpty)
        let late = q.attached
        q.attachOnly(in: store) {
            try? await Task.sleep(for: .milliseconds(50))
            return png
        }
        let reading = q.attached
        q.discard()
        try await until("the late picture is read") { reading.reading == 0 }
        #expect(late.isEmpty && q.attached.isEmpty && files(store).isEmpty, "a picture that comes after cancel is not kept")
        q.attachOnly(in: store) { nil }
        try await until("the fault is said") { q.error != nil }
        #expect(q.attached.isEmpty)
    }

    private final class Question: QuestionWindow {
        let message = QuickStage.message()
        var onLeave: () -> Void = {}
        var onEnd: () -> Void = {}
        var isShown = false
        var places: [QuickPlace] = []
        var windowNumber: CGWindowID? { nil }
        var visibleBotId: String? { nil }
        func show(_ app: AppModel, place: QuickPlace) {
            message.open(asBefore: place == .asBefore)
            isShown = true
            places.append(place)
        }
        func hide() { isShown = false }
        func leave() {
            hide()
            onLeave()
        }
    }

    private struct Scene {
        var ask: ScreenAsk
        var question: Question
        var store: AcornStore
        var app: AppModel
        var lock: AppLock
        var hub: SystemHub
    }

    private func scene() async throws -> Scene {
        let space = SharedSpace(root: FileManager.default.temporaryDirectory.appendingPathComponent("acorn-screen-\(UUID().uuidString)"))
        space.writeSettingsFromApp(SharedSettings(lock: AppLockSettings(isOn: true, delay: .now)))
        let hub = SystemHub(space: space, shared: nil, authenticator: FakeAuthenticator())
        await hub.lock.unlock()
        let store = await QuickStage.store(QuickServer()), app = AppModel(store: store), question = Question()
        app.system = hub
        try #require(!app.isLocked)
        return Scene(ask: ScreenAsk(window: question, present: { _, _ in nil }), question: question, store: store, app: app, lock: hub.lock, hub: hub)
    }

    private func choose(_ s: Scene) throws {
        s.ask.choose(on: try screen(second), frame: second, visible: second, app: s.app, hiding: [s.question])
        #expect(s.ask.isChoosing && !s.question.isShown && !s.ask.isKept)
    }

    private func ask(_ s: Scene) async throws {
        s.question.show(s.app, place: .underPointer)
        s.question.message.text = "What is this?"
        s.question.message.attach(picture: try QuickStage.picture(), in: s.store)
    }

    @Test func aSecondChoiceThatEndsBringsTheQuestionBack() async throws {
        let s = try await scene()
        try await ask(s)
        for turn in 1...2 {
            try choose(s)
            s.ask.stopChoosing()
            try await until("the question is back") { s.question.isShown }
            #expect(!s.ask.isChoosing && !s.ask.isKept && s.question.places.count == turn + 1 && s.question.places.last == .asBefore)
            #expect(s.question.message.text == "What is this?" && s.question.message.attached.list.count == 1 && files(s.store).count == 1)
        }
        s.question.leave()
        #expect(s.ask.isKept)
        try choose(s)
        s.ask.stopChoosing()
        try await until("a question that was left during the capture is back too") { s.question.isShown }
        try choose(s)
        s.ask.end()
        try await Task.sleep(for: .milliseconds(50))
        #expect(!s.question.isShown && files(s.store).isEmpty && !s.question.message.hasSomethingToKeep)
    }

    @Test func anInterruptedSecondChoiceKeepsTheQuestionWithoutTakingTheKeyboard() async throws {
        let s = try await scene()
        try await ask(s)
        try choose(s)
        NSWorkspace.shared.notificationCenter.post(name: NSWorkspace.activeSpaceDidChangeNotification, object: nil)
        try await until("the choice ends") { !s.ask.isChoosing }
        try await Task.sleep(for: .milliseconds(50))
        #expect(s.ask.isKept && !s.question.isShown && s.question.places.count == 1)
        s.ask.pressed(s.app, hiding: [])
        #expect(s.question.isShown && !s.ask.isKept && s.question.message.text == "What is this?" && s.question.message.attached.list.count == 1)
    }

    @Test func aFirstChoiceThatEndsShowsNothing() async throws {
        let s = try await scene()
        try choose(s)
        s.ask.stopChoosing()
        try await Task.sleep(for: .milliseconds(50))
        #expect(!s.ask.isChoosing && s.question.places.isEmpty)
    }

    @Test func aKeptQuestionIsNotForgottenWhileItIsOpen() async throws {
        let s = try await scene()
        try await ask(s)
        s.question.message.choose("scout")
        s.question.leave()
        #expect(s.ask.isKept)
        s.lock.lockNow()
        try #require(s.app.isLocked)
        s.ask.pressed(s.app, hiding: [])
        #expect(!s.ask.isKept && s.question.isShown && s.question.places.last == .asBefore && s.question.message.text == "What is this?")
    }

    @Test func aKeptQuestionKeepsItsBot() {
        let name = "screen-bot-\(UUID().uuidString)", defaults = UserDefaults(suiteName: name)!
        defer { defaults.removePersistentDomain(forName: name) }
        let kept = QuickMessage(defaults: defaults), other = QuickMessage(defaults: defaults)
        kept.choose("scout")
        other.choose("pip")
        kept.open(asBefore: true)
        #expect(kept.botId == "scout")
        kept.open()
        #expect(kept.botId == "pip")
    }

    @Test func sleepASpaceChangeAndTheLockEndTheChoice() async throws {
        let s = try await scene()
        for name in ScreenInterruptions.ofTheWorkspace {
            try choose(s)
            NSWorkspace.shared.notificationCenter.post(name: name, object: nil)
            try await until("\(name.rawValue) ends it") { !s.ask.isChoosing }
        }
        try choose(s)
        s.lock.lockNow()
        try await until("the lock ends it") { !s.ask.isChoosing }
    }

    @Test func nothingIsWrittenBehindTheLock() async throws {
        let s = try await scene(), frozen = try screen(second)
        var shown: ScreenChoice?
        let ask = ScreenAsk(window: s.question, present: { choice, _ in
            shown = choice
            return nil
        })
        func click() throws {
            ask.choose(on: frozen, frame: second, visible: second, app: s.app, hiding: [])
            let choice = try #require(shown)
            choice.press(at: CGPoint(x: 2000, y: 300))
            choice.release(at: CGPoint(x: 2000, y: 300))
        }
        try click()
        s.lock.lockNow()
        try await until("the cut is over") { s.question.message.attached.reading == 0 }
        #expect(files(s.store).isEmpty && !ask.isChoosing, "the lock came during the cut")
        try click()
        #expect(files(s.store).isEmpty && s.question.message.attached.reading == 0 && !ask.isChoosing)
        await s.lock.unlock()
        try click()
        try await until("the area is there") { s.question.message.attached.list.count == 1 }
    }

    @Test func aQuickClickNeverTakesAnOldControl() async throws {
        let hand = Hand(), window = CGRect(x: 1600, y: 100, width: 400, height: 300), button = CGRect(x: 1650, y: 150, width: 80, height: 30)
        let find: ScreenChoice.FindControl = { point, _ in
            if button.contains(point) { return button }
            try? await Task.sleep(for: .seconds(5))
            return nil
        }
        let c = ScreenChoice(try screen(second, windows: [ScreenWindow(pid: 7, frame: window)]), findControl: find, onChosen: { hand.chosen.append($0) }, onCancel: {})
        c.move(to: CGPoint(x: 1660, y: 160))
        try await until("the button is marked") { c.marked == button }
        c.move(to: CGPoint(x: 1900, y: 350))
        #expect(c.marked == button, "the mark waits for the answer")
        c.press(at: CGPoint(x: 1900, y: 350))
        c.release(at: CGPoint(x: 1900, y: 350))
        #expect(hand.chosen == [window])
    }

    @Test func oneLookupHasOneLimit() {
        let start = ContinuousClock.now, patience = ScreenControl.Patience(from: start)
        #expect(patience.seconds(at: start) == 0.25)
        #expect(abs((patience.seconds(at: start + .milliseconds(300)) ?? 0) - 0.1) < 0.001)
        #expect(patience.seconds(at: start + .milliseconds(400)) == nil && patience.seconds(at: start + .seconds(9)) == nil)
    }

    @Test func thePictureGoesWithTheOldAccount() async throws {
        let q = QuickStage.message(), png = try QuickStage.picture()
        var old: AcornStore? = await QuickStage.store(QuickServer())
        let folder = try #require(old).outbox.directory.appendingPathComponent("files").path
        q.attach(picture: png, in: try #require(old))
        #expect(try FileManager.default.contentsOfDirectory(atPath: folder).count == 1)
        old = nil
        q.use(await QuickStage.store(QuickServer()))
        #expect(try FileManager.default.contentsOfDirectory(atPath: folder).isEmpty && q.attached.isEmpty)
    }
}
#endif
