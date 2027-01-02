#if os(macOS)
import AppKit
import SwiftUI

@MainActor
final class KeptQuestion {
    private let time: Duration
    private var forgetting: Task<Void, Never>?
    var isKept: Bool { forgetting != nil }

    init(for time: Duration = .seconds(60)) { self.time = time }

    func keep(then forget: @escaping () -> Void) {
        forgetting?.cancel()
        forgetting = Task {
            guard (try? await Task.sleep(for: time)) != nil, !Task.isCancelled else { return }
            forgetting = nil
            forget()
        }
    }

    func stop() {
        forgetting?.cancel()
        forgetting = nil
    }
}

@MainActor
protocol QuestionWindow: AnyObject {
    var message: QuickMessage { get }
    var onLeave: () -> Void { get set }
    var onEnd: () -> Void { get set }
    var isShown: Bool { get }
    var windowNumber: CGWindowID? { get }
    var visibleBotId: String? { get }
    func show(_ app: AppModel, place: QuickPlace)
    func hide()
}

@MainActor
final class ScreenInterruptions {
    static let ofTheWorkspace = [NSWorkspace.willSleepNotification, NSWorkspace.screensDidSleepNotification,
                                 NSWorkspace.sessionDidResignActiveNotification, NSWorkspace.activeSpaceDidChangeNotification]
    private var observers: [(NotificationCenter, any NSObjectProtocol)] = []
    private var onInterruption: (() -> Void)?

    init(of app: AppModel, then stop: @escaping () -> Void) {
        onInterruption = stop
        for name in Self.ofTheWorkspace { observe(name, NSWorkspace.shared.notificationCenter) }
        observe(NSApplication.didChangeScreenParametersNotification, .default)
        observe(Notification.Name("com.apple.screenIsLocked"), DistributedNotificationCenter.default())
        watchLock(of: app)
    }

    func stop() {
        onInterruption = nil
        for (center, observer) in observers { center.removeObserver(observer) }
        observers = []
    }

    private func observe(_ name: Notification.Name, _ center: NotificationCenter) {
        observers.append((center, center.addObserver(forName: name, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.onInterruption?() }
        }))
    }

    private func watchLock(of app: AppModel) {
        withObservationTracking { _ = app.isLocked } onChange: { [weak self, weak app] in
            Task { @MainActor in
                guard let self, let app, let onInterruption = self.onInterruption else { return }
                if app.isLocked { onInterruption() } else { self.watchLock(of: app) }
            }
        }
    }
}

@MainActor
final class ScreenAsk {
    enum Step: Equatable { case cancel, refuse, reopen, freeze, explain, notReady }
    typealias Present = @MainActor (ScreenChoice, NSRect) -> NSPanel?

    let key = QuickKey(slot: .askScreen)
    let window: any QuestionWindow
    private let kept: KeptQuestion
    private let present: Present
    private var freezing: Task<Void, Never>?
    private var choice: ScreenChoice?
    private var panel: NSPanel?
    private var interruptions: ScreenInterruptions?
    private var bringsBack = false
    private weak var app: AppModel?

    var isChoosing: Bool { choice != nil || freezing != nil }
    var isKept: Bool { kept.isKept }

    init(kept: KeptQuestion = KeptQuestion(), window: any QuestionWindow = QuickWindow(), present: @escaping Present = ScreenAsk.cover) {
        self.kept = kept
        self.window = window
        self.present = present
        window.onLeave = { [weak self] in self?.left() }
        window.onEnd = { [weak self] in self?.end() }
    }

    static func cover(_ choice: ScreenChoice, _ screen: NSRect) -> NSPanel? {
        let panel = ScreenChoicePanel(choice, on: screen)
        panel.showAtOnce()
        return panel
    }

    static func step(isChoosing: Bool, isModal: Bool, isKept: Bool, isReady: Bool, isAllowed: Bool) -> Step {
        if isChoosing { return .cancel }
        if isModal { return .refuse }
        if isKept { return .reopen }
        if !isReady { return .notReady }
        return isAllowed ? .freeze : .explain
    }

    func pressed(_ app: AppModel, hiding others: [any QuestionWindow]) {
        let isReady = app.store.map { !$0.bots.isEmpty } == true && !app.isOnboarding && !app.isLocked
        switch Self.step(isChoosing: isChoosing, isModal: Self.hasModalWindow, isKept: isKept, isReady: isReady, isAllowed: ScreenGrab.isAllowed) {
        case .cancel: stopChoosing()
        case .refuse: NSSound.beep()
        case .reopen: open(app, .asBefore)
        case .notReady: open(app, .underPointer)
        case .explain:
            window.message.needsScreenAccess = true
            open(app, .underPointer)
        case .freeze: freeze(app, hiding: others + [window])
        }
    }

    private static var hasModalWindow: Bool { NSApp?.modalWindow != nil }

    private func open(_ app: AppModel, _ place: QuickPlace) {
        kept.stop()
        bringsBack = false
        window.show(app, place: place)
    }

    private func freeze(_ app: AppModel, hiding windows: [any QuestionWindow]) {
        guard let screen = NSScreen.containing(NSEvent.mouseLocation), let id = screen.displayID else { return }
        watch(app)
        freezing = Task { await show(screen, display: id, app: app, hiding: windows) }
    }

    private func watch(_ app: AppModel) {
        self.app = app
        interruptions?.stop()
        interruptions = ScreenInterruptions(of: app) { [weak self] in self?.interrupt() }
    }

    private func show(_ screen: NSScreen, display: CGDirectDisplayID, app: AppModel, hiding windows: [any QuestionWindow]) async {
        let bounds = CGDisplayBounds(display), own = windows.compactMap(\.windowNumber)
        let list = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [[String: Any]] ?? []
        do {
            let image = try await ScreenGrab.picture(of: display, scale: screen.backingScaleFactor, without: own)
            guard !Task.isCancelled else { return }
            guard !app.isLocked, !Self.hasModalWindow else { return cancelled() }
            let frozen = FrozenScreen(image: image, bounds: bounds, windows: ScreenWindow.list(list, on: bounds, without: Set(own)))
            choose(on: frozen, frame: screen.frame, visible: screen.visibleFrame, app: app, hiding: windows)
        } catch {
            guard !Task.isCancelled else { return }
            closeChoice()
            open(app, window.isShown ? .asBefore : .underPointer)
            window.message.error = AcornError.from(error)
        }
    }

    func choose(on frozen: FrozenScreen, frame: NSRect, visible: NSRect, app: AppModel, hiding windows: [any QuestionWindow]) {
        freezing = nil
        bringsBack = bringsBack || window.isShown || kept.isKept
        kept.stop()
        for w in windows { w.hide() }
        let look: ScreenChoice.FindControl = { point, window in await ScreenControl.frame(at: point, in: window) }
        let choice = ScreenChoice(frozen, findControl: ScreenControl.isAllowed ? look : nil,
                                  onChosen: { [weak self] area in self?.chosen(area, on: frozen, visible: visible, app: app) },
                                  onCancel: { [weak self] in self?.cancelled() })
        choice.move(to: ScreenPlace.flipped(NSEvent.mouseLocation))
        self.choice = choice
        watch(app)
        panel = present(choice, frame)
    }

    private func chosen(_ area: CGRect, on frozen: FrozenScreen, visible: NSRect, app: AppModel) {
        guard let store = app.store, !app.isLocked else { return cancelled() }
        window.message.attachOnly(in: store) { [weak app] in
            let png = await Task.detached { frozen.png(of: area) }.value
            return app?.isLocked == false ? png : nil
        }
        open(app, .beside(ScreenPlace.flipped(area), in: visible))
        closeChoice()
    }

    func stopChoosing() { if let choice { choice.cancel() } else { cancelled() } }

    private func interrupt() { if let choice { choice.interrupt() } else { cancelled() } }

    private func cancelled() {
        let wasInterrupted = choice?.wasInterrupted == true
        closeChoice()
        guard bringsBack else { return }
        if wasInterrupted {
            bringsBack = false
            left()
            return
        }
        Task {
            guard bringsBack, !isChoosing, let app else { return }
            open(app, .asBefore)
        }
    }

    private func closeChoice() {
        freezing?.cancel()
        freezing = nil
        interruptions?.stop()
        interruptions = nil
        choice = nil
        let old = panel
        panel = nil
        old?.orderOut(nil)
        old?.contentView = nil
    }

    private func left() {
        if window.message.hasSomethingToKeep { kept.keep { [weak self] in self?.window.message.discard() } } else { window.message.discard() }
    }

    func end() {
        bringsBack = false
        closeChoice()
        kept.stop()
        window.message.discard()
    }
}

@MainActor
enum ScreenPlace {
    private static var primaryHeight: CGFloat { NSScreen.screens.first?.frame.maxY ?? 0 }
    static func flipped(_ area: CGRect) -> CGRect { flipped(area, primaryHeight: primaryHeight) }
    static func flipped(_ point: CGPoint) -> CGPoint { CGPoint(x: point.x, y: primaryHeight - point.y) }
    nonisolated static func flipped(_ area: CGRect, primaryHeight: CGFloat) -> CGRect {
        CGRect(x: area.minX, y: primaryHeight - area.maxY, width: area.width, height: area.height)
    }
}

@_spi(Tools)
public struct ScreenChoiceStage: NSViewRepresentable {
    private let choice: ScreenChoice

    public init(_ image: CGImage, size: CGSize, windows: [CGRect], controls: [CGRect], chosen: @escaping (CGRect) -> Void, cancelled: @escaping () -> Void) {
        let screen = FrozenScreen(image: image, bounds: CGRect(origin: .zero, size: size), windows: windows.map { ScreenWindow(pid: 1, frame: $0) })
        choice = ScreenChoice(screen, findControl: { point, window in
            ScreenControl.best(of: controls.map { ScreenControl.Part(role: kAXButtonRole, frame: $0) }, at: point, in: window.frame)
        }, onChosen: { area in
            QuickMessageCenter.shared.ask.window.message.attachOnly(in: Self.store) { screen.png(of: area) }
            chosen(area)
        }, onCancel: cancelled)
    }

    public static var store: AcornStore!

    public func makeNSView(context: Context) -> NSView { ScreenChoiceSurface(choice) }
    public func updateNSView(_ view: NSView, context: Context) {}
}
#endif
