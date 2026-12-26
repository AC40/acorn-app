#if os(macOS)
import AppKit
import SwiftUI

/// A short message to a bot from anywhere, and what the bot answers.
@MainActor
@Observable
final class QuickMessage {
    static let botKey = "quickMessage.bot"

    /// Where the last message stands.
    enum Phase: Equatable {
        case writing, sending
        /// The server cannot be reached; the message goes out by itself later.
        case offline
        /// The server refused it.
        case refused
        /// The bot does something else first.
        case waiting
        case working, answered
        /// It ended without an answer.
        case stopped
    }

    var text = ""
    private(set) var botId: String?
    /// The message that was sent last.
    private(set) var sent: OutgoingMessage?
    private(set) var error: AcornError?
    /// The answer was on screen when it was complete.
    private(set) var wasSeen = false
    @ObservationIgnored private let defaults: UserDefaults

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        botId = defaults.string(forKey: Self.botKey)
    }

    /// The bot it goes to: the one chosen last, else the first in the list.
    func bot(in store: AcornStore) -> Bot? { store.bot(botId) ?? store.bots.first }

    func choose(_ id: String) {
        botId = id
        defaults.set(id, forKey: Self.botKey)
    }

    /// ⇥ and ⇧⇥ go through the bots.
    func step(_ by: Int, in store: AcornStore) {
        guard let next = AppModel.neighbour(of: bot(in: store)?.id, in: store.bots.map(\.id), by: by) else { return }
        choose(next)
    }

    /// "@nova what is new?" goes to Nova: the name is taken out of the text.
    static func addressee(_ text: String, bots: [Bot]) -> (Bot, String)? {
        guard text.hasPrefix("@") else { return nil }
        let word = text.dropFirst().prefix { !$0.isWhitespace && $0 != "," && $0 != ":" }
        guard !word.isEmpty, let bot = bots.first(where: { $0.handle.caseInsensitiveCompare(String(word)) == .orderedSame || $0.name.caseInsensitiveCompare(String(word)) == .orderedSame }) else { return nil }
        let rest = text.dropFirst(1 + word.count).drop { $0 == "," || $0 == ":" || $0.isWhitespace }
        return rest.isEmpty ? nil : (bot, String(rest))
    }

    func send(_ store: AcornStore) {
        var body = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !body.isEmpty, var target = bot(in: store) else { return }
        if let (other, rest) = Self.addressee(body, bots: store.bots) {
            target = other
            body = rest
            choose(other.id)
        }
        error = nil
        wasSeen = false
        let thread = store.thread(for: target)
        do { sent = try thread.post(MessageDraft(text: body)) } catch {
            self.error = AcornError.from(error)
            return
        }
        text = ""
        if !thread.loaded { Task { await thread.loadInitial() } }
    }

    /// The message in its thread: this device's copy, then the server's.
    func item(in store: AcornStore) -> Item? {
        guard let sent, let bot = store.bot(sent.ownerId) else { return nil }
        return store.thread(for: bot).items.first { $0.clientId == sent.id }
    }

    /// What the bot said and did since the message, without its steps.
    func answers(in store: AcornStore) -> [Item] {
        guard let item = item(in: store), let bot = store.bot(sent?.ownerId) else { return [] }
        let thread = store.thread(for: bot)
        guard let from = thread.items.firstIndex(where: { $0.id == item.id }) else { return [] }
        let after = thread.items[(from + 1)...]
        // The next message of the user starts something else.
        let own = after.prefix { $0.kind != .userMessage || $0.status == .queued }
        return own.filter { ($0.kind == .assistantMessage && !($0.text ?? "").isEmpty) || $0.kind == .error }
    }

    func approvals(in store: AcornStore) -> [ApprovalRequest] {
        guard let bot = store.bot(sent?.ownerId) else { return [] }
        return store.pendingApprovals.filter { $0.threadId == bot.threadId }
    }

    func phase(in store: AcornStore) -> Phase {
        guard let item = item(in: store), let bot = store.bot(sent?.ownerId) else { return .writing }
        switch item.localSend?.stage {
        case .uploading, .sending: return .sending
        case .waiting: return .offline
        case .failed: return .refused
        case nil: break
        }
        if item.status == .queued { return .waiting }
        let thread = store.thread(for: bot)
        let answers = answers(in: store)
        if answers.contains(where: { $0.status == .streaming }) { return .working }
        guard let from = thread.items.firstIndex(where: { $0.id == item.id }) else { return .writing }
        let ended = thread.items[from...].contains { $0.kind == .turnSummary || $0.kind == .error }
        if !ended, bot.status.state.isBusy || answers.isEmpty { return .working }
        return answers.isEmpty ? .stopped : .answered
    }

    /// The panel shows a complete answer: it counts as read.
    func markSeen(in store: AcornStore) {
        guard phase(in: store) == .answered, let bot = store.bot(sent?.ownerId) else { return }
        wasSeen = true
        store.thread(for: bot).markRead()
    }

    /// A panel that opens again is empty when its answer was read, else it
    /// shows the answer. The text that was not sent stays.
    func open() { if wasSeen { clear() } }

    func clear() {
        sent = nil
        error = nil
        wasSeen = false
    }
}

/// The panel of the quick message, and the key that opens it.
@MainActor
public final class QuickMessageCenter {
    public static let shared = QuickMessageCenter()
    let key = QuickKey()
    let message = QuickMessage()
    private var panel: QuickPanel?
    private weak var app: AppModel?

    /// Takes the global key. Only the app itself calls this, at its start.
    public func start(app: AppModel) {
        self.app = app
        key.start(system: CarbonHotKeys()) { [weak self] in self?.toggle() }
    }

    /// The bot whose answer the user is reading in the panel.
    public var visibleBotId: String? { panel?.isVisible == true && app?.isLocked != true ? message.sent?.ownerId : nil }

    public func toggle() {
        if let panel, panel.isVisible { close() } else if let app { open(app) }
    }

    public func open(_ app: AppModel) {
        guard Self.isAllowed else { return }
        self.app = app
        message.open()
        let panel = panel ?? makePanel(app)
        self.panel = panel
        panel.place()
        // The app in front stays in front: only the keyboard comes here.
        panel.makeKeyAndOrderFront(nil)
    }

    /// The keyboard back to the panel, after the question of the app lock.
    private func takeKeys() { if let panel, panel.isVisible { panel.makeKeyAndOrderFront(nil) } }

    public func close() { panel?.orderOut(nil) }

    private func makePanel(_ app: AppModel) -> QuickPanel {
        let panel = QuickPanel(contentRect: NSRect(x: 0, y: 0, width: QuickPanel.size.width, height: QuickPanel.size.height),
                               styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: true)
        panel.contentView = NSHostingView(rootView: QuickMessageView(
            message: message, isVisible: { [weak self] in self?.visibleBotId != nil }, takeKeys: { [weak self] in self?.takeKeys() },
            close: { [weak self] in self?.close() }, reshaped: { [weak panel] in panel?.invalidateShadow() }).environment(app))
        panel.onResign = { [weak self] in
            // The question of the app lock takes the keyboard: the panel waits for the answer.
            guard self?.app?.system?.lock.isAsking != true else { return }
            self?.close()
        }
        return panel
    }
}

/// For the tools that take pictures, which never show the panel itself: it comes to the front.
@_spi(Tools)
extension QuickMessageCenter {
    public static var isAllowed = true

    /// What the panel shows, for a window of a tool.
    public func content(_ app: AppModel) -> some View {
        QuickMessageView(message: message, isVisible: { false }, takeKeys: {}, close: {}, reshaped: {})
            .environment(app).frame(width: QuickPanel.size.width, height: QuickPanel.size.height)
    }

    /// Types and sends as the panel does.
    public func fill(_ text: String, bot: String?, send store: AcornStore?) {
        if let bot { message.choose(bot) }
        message.text = text
        if let store { message.send(store) }
    }
}

/// A window that takes the keyboard without bringing Acorn to the front. It
/// is as high as it can get and clear below its content, where clicks go
/// through to what is under it.
final class QuickPanel: NSPanel {
    static let size = CGSize(width: 680, height: 620)
    var onResign: () -> Void = {}

    override init(contentRect: NSRect, styleMask style: NSWindow.StyleMask, backing: NSWindow.BackingStoreType, defer flag: Bool) {
        super.init(contentRect: contentRect, styleMask: style, backing: backing, defer: flag)
        level = .floating
        collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .ignoresCycle]
        isOpaque = false
        backgroundColor = .clear
        hasShadow = true
        hidesOnDeactivate = false
        isReleasedWhenClosed = false
        animationBehavior = .none
        title = String(localized: "Quick Message")
        setAccessibilityLabel(String(localized: "Quick message to a bot"))
    }

    override var canBecomeKey: Bool { true }
    override var canBecomeMain: Bool { false }

    override func resignKey() {
        super.resignKey()
        // A menu or a sheet of the panel itself is no reason to go.
        if attachedSheet == nil { onResign() }
    }

    /// The upper part of the screen with the pointer.
    func place() {
        let mouse = NSEvent.mouseLocation
        guard let screen = NSScreen.screens.first(where: { NSMouseInRect(mouse, $0.frame, false) }) ?? NSScreen.main else { return }
        setFrame(Self.frame(in: screen.visibleFrame), display: false)
    }

    static func frame(in area: NSRect) -> NSRect {
        let h = min(size.height, area.height - 40), w = min(size.width, area.width - 40)
        let top = area.maxY - max(20, min(area.height * 0.2, area.height - h - 20))
        return NSRect(x: (area.midX - w / 2).rounded(), y: (top - h).rounded(), width: w, height: h)
    }
}
#endif
