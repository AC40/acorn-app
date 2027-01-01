#if os(macOS)
import AcornKit
import AppKit
import SwiftUI

@MainActor
@Observable
public final class CallDesk {
    public struct Call: Identifiable {
        public let id = UUID()
        public let bot: Bot
        public fileprivate(set) var voice: (any LiveVoice)?

        public var isMuted: Bool { voice?.isMuted == true }
        public var hasStopped: Bool { voice?.hasStopped == true }
    }

    public private(set) var current: Call?
    @ObservationIgnored private(set) var panel: CallPanel?
    @ObservationIgnored private let present: @MainActor (CallPanel) -> Void

    init(present: @escaping @MainActor (CallPanel) -> Void = CallDesk.putOnScreen) {
        self.present = present
    }

    static func putOnScreen(_ panel: CallPanel) {
        if let toolsPresent { toolsPresent(panel) } else { panel.appear() }
    }

    func isOnScreen(with botId: String) -> Bool {
        current?.bot.id == botId && panel?.isVisible == true && panel?.isMiniaturized == false
    }

    func start(_ bot: Bot, content: (_ attach: @escaping (any LiveVoice) -> Void, _ hangUp: @escaping () -> Void) -> some View) {
        if let current, current.bot.id == bot.id, !current.hasStopped { return show() }
        end()
        let call = Call(bot: bot), panel = CallPanel(botName: bot.name)
        current = call
        self.panel = panel
        panel.show(content({ [weak self] in self?.attach($0, to: call.id) }, { [weak self] in self?.end(call.id) }))
        panel.onClose = { [weak self] in self?.end(call.id) }
        present(panel)
    }

    func show() { if let panel { present(panel) } }

    public func toggleMute() {
        guard let voice = current?.voice, !voice.hasStopped else { return }
        voice.isMuted.toggle()
    }

    func muteForOtherSound() -> Bool {
        guard let voice = current?.voice, !voice.hasStopped, !voice.isMuted else { return false }
        voice.isMuted = true
        return true
    }

    public func end() { if let current { end(current.id) } }

    private func end(_ id: UUID) {
        guard let call = current, call.id == id else { return }
        let panel = panel
        current = nil
        self.panel = nil
        call.voice?.stop()
        panel?.close()
    }

    private func attach(_ voice: any LiveVoice, to id: UUID) {
        guard current?.id == id else { return voice.stop() }
        current?.voice = voice
    }
}

@_spi(Tools)
extension CallDesk {
    public static var toolsPresent: ((NSPanel) -> Void)?
    public var window: NSPanel? { panel }

    public func begin(_ bot: Bot, _ content: (_ attach: @escaping (any LiveVoice) -> Void, _ hangUp: @escaping () -> Void) -> AnyView) {
        start(bot, content: content)
    }
}

final class CallPanel: NSPanel {
    static let size = CGSize(width: 380, height: 580)
    static let smallest = CGSize(width: 340, height: 540)
    static let margin: CGFloat = 20
    private static let frameName = "call.window"
    var onClose: () -> Void = {}

    init(botName: String) {
        super.init(contentRect: NSRect(origin: .zero, size: Self.size),
                   styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView, .nonactivatingPanel], backing: .buffered, defer: true)
        title = String(localized: "Call with \(botName)")
        titleVisibility = .hidden
        titlebarAppearsTransparent = true
        level = .floating
        collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary]
        hidesOnDeactivate = false
        isReleasedWhenClosed = false
        appearance = NSAppearance(named: .darkAqua)
        backgroundColor = .black
        contentMinSize = Self.smallest
        standardWindowButton(.zoomButton)?.isHidden = true
        identifier = NSUserInterfaceItemIdentifier("call")
    }

    override var canBecomeKey: Bool { true }
    override var canBecomeMain: Bool { false }

    func show(_ content: some View) {
        let host = NSHostingView(rootView: content)
        host.sizingOptions = []
        contentView = Self.containerThatKeepsTheWindowMinimum(host)
    }

    private static func containerThatKeepsTheWindowMinimum(_ host: NSView) -> NSView {
        let container = NSView(frame: NSRect(origin: .zero, size: size))
        host.frame = container.bounds
        host.autoresizingMask = [.width, .height]
        container.addSubview(host)
        return container
    }

    func appear() {
        placeOnScreen()
        bringToFront()
    }

    private func placeOnScreen() {
        let restored = setFrameUsingName(Self.frameName)
        if !restored || !Self.isLargeEnough(frame.size) || !Self.canBeReached(frame, on: NSScreen.screens.map(\.visibleFrame)),
           let screen = NSApp.mainWindow?.screen ?? NSScreen.main {
            setFrame(Self.firstFrame(in: screen.visibleFrame), display: false)
        }
        setFrameAutosaveName(Self.frameName)
    }

    func bringToFront() {
        if isMiniaturized { deminiaturize(nil) }
        makeKeyAndOrderFront(nil)
    }

    override func close() {
        setFrameAutosaveName("")
        super.close()
        contentView = nil
        onClose()
    }

    static func firstFrame(in area: NSRect) -> NSRect {
        let w = min(size.width, area.width - 2 * margin), h = min(size.height, area.height - 2 * margin)
        return NSRect(x: area.maxX - margin - w, y: area.maxY - margin - h, width: w, height: h)
    }

    static func isLargeEnough(_ size: CGSize) -> Bool {
        size.width >= smallest.width && size.height >= smallest.height
    }

    static func canBeReached(_ frame: NSRect, on areas: [NSRect]) -> Bool {
        let titleBar = NSRect(x: frame.minX, y: frame.maxY - 28, width: frame.width, height: 28)
        return areas.contains { let seen = $0.intersection(titleBar); return seen.width >= 100 && seen.height >= 20 }
    }
}
#endif
