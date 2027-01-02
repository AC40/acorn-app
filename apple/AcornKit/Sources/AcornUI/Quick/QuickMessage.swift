#if os(macOS)
import AppKit
import SwiftUI

@MainActor
@Observable
final class QuickMessage {
    static let botKey = "quickMessage.bot"

    enum Phase: Equatable {
        case writing, sending
        case offline
        case refused
        case waiting
        case working, answered
        case stopped
    }

    var text = ""
    var selection = NSRange(location: 0, length: 0)
    private(set) var attached = DraftFiles(staysHereUntilSent: true)
    private(set) var botId: String?
    private(set) var sent: OutgoingMessage?
    var error: AcornError?
    private(set) var wasSeen = false
    var needsScreenAccess = false
    private(set) var dropOnField = false
    @ObservationIgnored private(set) var dragsOver = 0
    @ObservationIgnored private(set) var arrivals = 0
    @ObservationIgnored let editor = ComposerEditor()
    @ObservationIgnored private var filesOutbox: Outbox?
    @ObservationIgnored private let defaults: UserDefaults

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        botId = defaults.string(forKey: Self.botKey)
        hearErrors()
    }

    private func hearErrors() {
        attached.onError = { [weak self] e in
            var e = e
            if e.code == "drop" { e.hint = String(localized: "Copy it in Finder and paste it here instead.") }
            self?.error = e
            Haptics.error()
        }
    }

    func use(_ store: AcornStore) {
        guard filesOutbox !== store.outbox else { return }
        dropFiles()
        filesOutbox = store.outbox
    }

    private func dropFiles() {
        attached.close(discardingIn: filesOutbox)
        attached = DraftFiles(staysHereUntilSent: true)
        hearErrors()
    }

    var hasSomethingToKeep: Bool { !text.isEmpty || attached.isInUse || sent != nil && !wasSeen }

    func discard() {
        dropFiles()
        text = ""
        selection = NSRange(location: 0, length: 0)
        needsScreenAccess = false
        clear()
    }

    private func filesForNew(in store: AcornStore) -> DraftFiles {
        use(store)
        error = nil
        arrivals += 1
        return attached
    }

    func attach(_ urls: [URL], in store: AcornStore) { filesForNew(in: store).add(urls, store: store) }
    func attach(picture: Data, in store: AcornStore) { filesForNew(in: store).add(picture: picture, store: store) }
    func attach(longText: String, in store: AcornStore) { filesForNew(in: store).add(longText: longText, store: store) }

    func attachDisplay(in store: AcornStore, take: @escaping () async throws -> Data) {
        needsScreenAccess = !ScreenGrab.isAllowed
        guard !needsScreenAccess else { return }
        filesForNew(in: store).add(store: store) { (ScreenGrab.name(), "image/png", try await take()) }
        editor.focus()
    }

    func attachOnly(in store: AcornStore, take: @escaping () async -> Data?) {
        dropFiles()
        filesForNew(in: store).add(store: store) {
            guard let data = await take() else { throw ScreenGrab.failed }
            return (ScreenGrab.name(), "image/png", data)
        }
    }

    func attach(dropped: [NSItemProvider], in store: AcornStore) {
        filesForNew(in: store).add(dropped: dropped, store: store)
        editor.focus()
    }

    func putBack(_ file: DraftFile, in store: AcornStore) {
        guard let data = store.outbox.data(of: file) else { return }
        let pasted = String(decoding: data, as: UTF8.self), at = min(NSMaxRange(selection), text.utf16.count)
        let edit = ComposerEdit(range: NSRange(location: at, length: 0), text: pasted, selection: NSRange(location: at + pasted.utf16.count, length: 0))
        text = edit.applied(to: text)
        selection = edit.selection
        attached.remove(file, store: store)
        editor.focus()
    }

    func dragged(over: Bool) { if over { dragsOver += 1 } }

    func dragged(overField: Bool) {
        dropOnField = overField
        dragged(over: overField)
    }

    func bot(in store: AcornStore) -> Bot? { store.bot(botId) ?? store.bots.first }

    func choose(_ id: String) {
        botId = id
        defaults.set(id, forKey: Self.botKey)
    }

    func step(_ by: Int, in store: AcornStore) {
        guard let next = AppModel.neighbour(of: bot(in: store)?.id, in: store.bots.map(\.id), by: by) else { return }
        choose(next)
    }

    static func addressee(_ text: String, bots: [Bot], nameIsEnough: Bool = false) -> (Bot, String)? {
        guard text.hasPrefix("@") else { return nil }
        let word = text.dropFirst().prefix { !$0.isWhitespace && $0 != "," && $0 != ":" }
        guard !word.isEmpty, let bot = bots.first(where: { $0.handle.caseInsensitiveCompare(String(word)) == .orderedSame || $0.name.caseInsensitiveCompare(String(word)) == .orderedSame }) else { return nil }
        let rest = text.dropFirst(1 + word.count).drop { $0 == "," || $0 == ":" || $0.isWhitespace }
        return rest.isEmpty && !nameIsEnough ? nil : (bot, String(rest))
    }

    private var draft: MessageDraft { MessageDraft(text: text, files: attached.list) }

    func canSend(in store: AcornStore) -> Bool { draft.canSend && attached.reading == 0 && !store.bots.isEmpty }

    func handleKey(_ key: ComposerKey, in store: AcornStore, close: () -> Void) -> Bool {
        switch key.name {
        case .return:
            guard !key.option, !key.control else { return false }
            if !key.command { send(store) }
        case .tab: step(key.shift ? -1 : 1, in: store)
        case .escape: close()
        case .up, .down: return false
        }
        return true
    }

    func send(_ store: AcornStore) {
        use(store)
        guard canSend(in: store), var target = bot(in: store) else { return }
        var body = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if let (other, rest) = Self.addressee(body, bots: store.bots, nameIsEnough: !attached.isEmpty) {
            target = other
            body = rest
            choose(other.id)
        }
        error = nil
        wasSeen = false
        let thread = store.thread(for: target)
        do { sent = try thread.post(MessageDraft(text: body, files: attached.list)) } catch {
            self.error = AcornError.from(error)
            return
        }
        text = ""
        selection = NSRange(location: 0, length: 0)
        attached.releaseWithoutDeleting()
        if !thread.loaded { Task { await thread.loadInitial() } }
    }

    func item(in store: AcornStore) -> Item? {
        guard let sent, let bot = store.bot(sent.ownerId) else { return nil }
        return store.thread(for: bot).items.first { $0.clientId == sent.id }
    }

    func sentFiles(in store: AcornStore) -> [AttachmentRef] {
        guard case .userMessage(let data)? = item(in: store)?.payload else { return [] }
        return data.attachments
    }

    func answers(in store: AcornStore) -> [Item] {
        guard let item = item(in: store), let bot = store.bot(sent?.ownerId) else { return [] }
        let thread = store.thread(for: bot)
        guard let from = thread.items.firstIndex(where: { $0.id == item.id }) else { return [] }
        let after = thread.items[(from + 1)...]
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

    func markSeen(in store: AcornStore) {
        guard phase(in: store) == .answered, let bot = store.bot(sent?.ownerId) else { return }
        wasSeen = true
        store.thread(for: bot).markRead()
    }

    func open(asBefore: Bool = false) {
        dropOnField = false
        if ScreenGrab.isAllowed { needsScreenAccess = false }
        if asBefore { return }
        botId = defaults.string(forKey: Self.botKey) ?? botId
        if wasSeen { clear() }
    }

    func clear() {
        sent = nil
        error = nil
        wasSeen = false
    }
}

@MainActor
final class QuickLeave {
    private let isPressed: () -> Bool
    private var deciding: Task<Void, Never>?

    init(isPressed: @escaping () -> Bool = { NSEvent.pressedMouseButtons & 1 == 1 }) { self.isPressed = isPressed }

    func cancel() {
        deciding?.cancel()
        deciding = nil
    }

    func decide(about message: QuickMessage, close: @escaping () -> Void, stay: @escaping () -> Void) {
        cancel()
        guard isPressed() else { return close() }
        let arrivals = message.arrivals, drags = message.dragsOver
        deciding = Task {
            while isPressed() {
                guard (try? await Task.sleep(for: .milliseconds(30))) != nil else { return }
            }
            if message.arrivals == arrivals, message.dragsOver != drags {
                guard (try? await Task.sleep(for: .milliseconds(300))) != nil else { return }
            }
            if message.arrivals == arrivals { close() } else { stay() }
        }
    }
}

enum QuickPlace: Equatable {
    case underPointer
    case asBefore
    case beside(NSRect, in: NSRect)
}

@MainActor
final class QuickWindow: QuestionWindow {
    let message = QuickMessage()
    var onLeave: () -> Void = {}
    var onEnd: () -> Void = {}
    private(set) var isShown = false
    private var panel: QuickPanel?
    private let leave = QuickLeave()
    private weak var app: AppModel?

    var windowNumber: CGWindowID? { panel.flatMap { CGWindowID(exactly: $0.windowNumber) } }
    var visibleBotId: String? { isShown && app?.isLocked != true ? message.sent?.ownerId : nil }

    func show(_ app: AppModel, place: QuickPlace) {
        guard QuickMessageCenter.isAllowed else { return }
        self.app = app
        leave.cancel()
        message.open(asBefore: place == .asBefore)
        let panel = panel ?? makePanel(app)
        self.panel = panel
        panel.place(place)
        isShown = true
        panel.makeKeyAndOrderFront(nil)
    }

    func hide() {
        leave.cancel()
        isShown = false
        panel?.orderOut(nil)
    }

    func end() {
        hide()
        onEnd()
    }

    private func takeKeys() { if isShown { panel?.makeKeyAndOrderFront(nil) } }

    private func cameToFront() {
        leave.cancel()
        message.editor.focus()
        if visibleBotId != nil, let store = app?.store { message.markSeen(in: store) }
    }

    private func takeDisplay() async throws -> Data {
        try await ScreenGrab.takeDisplay(under: NSEvent.mouseLocation, without: windowNumber.map { [$0] } ?? [])
    }

    private func wasLeft() {
        hide()
        onLeave()
    }

    private func makePanel(_ app: AppModel) -> QuickPanel {
        let panel = QuickPanel(contentRect: NSRect(x: 0, y: 0, width: QuickPanel.size.width, height: QuickPanel.size.height),
                               styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: true)
        panel.contentView = NSHostingView(rootView: QuickMessageView(
            message: message, isVisible: { [weak self] in self?.visibleBotId != nil }, takeKeys: { [weak self] in self?.takeKeys() },
            close: { [weak self] in self?.end() }, reshaped: { [weak panel] in panel?.invalidateShadow() },
            takeDisplay: { [weak self] in try await self?.takeDisplay() ?? Data() }).environment(app))
        panel.onResign = { [weak self] in
            guard let self, isShown, self.app?.system?.lock.isAsking != true else { return }
            leave.decide(about: message, close: { [weak self] in self?.wasLeft() }, stay: { [weak self] in self?.takeKeys() })
        }
        panel.onBecomeKey = { [weak self] in self?.cameToFront() }
        return panel
    }
}

@MainActor
public final class QuickMessageCenter {
    public static let shared = QuickMessageCenter()
    let key = QuickKey()
    let quick = QuickWindow()
    let ask = ScreenAsk()
    var keys: [QuickKey] { [key, ask.key] }
    private weak var app: AppModel?

    public func start(app: AppModel) {
        self.app = app
        let system = CarbonHotKeys()
        key.goesBefore(ask.key)
        key.start(system: system) { [weak self] in self?.toggle() }
        ask.key.start(system: system) { [weak self] in self?.askAboutScreen() }
        NotificationCenter.default.addObserver(forName: NSApplication.willTerminateNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                self?.ask.end()
                self?.quick.message.discard()
            }
        }
    }

    public var visibleBotId: String? { quick.visibleBotId ?? ask.window.visibleBotId }

    public func toggle() {
        if quick.isShown { close() } else if let app { open(app) }
    }

    public func open(_ app: AppModel) {
        self.app = app
        quick.show(app, place: .underPointer)
    }

    public func close() { quick.end() }

    private func askAboutScreen() {
        guard Self.isAllowed, let app else { return }
        ask.pressed(app, hiding: [quick])
    }
}

@_spi(Tools)
extension QuickMessageCenter {
    public static var isAllowed = true

    public func askContent(_ app: AppModel) -> some View {
        QuickMessageView(message: ask.window.message, isVisible: { false }, takeKeys: {}, close: {}, reshaped: {})
            .environment(app).frame(width: QuickPanel.size.width, height: QuickPanel.size.height)
    }

    public func content(_ app: AppModel) -> some View {
        QuickMessageView(message: quick.message, isVisible: { false }, takeKeys: {}, close: {}, reshaped: {})
            .environment(app).frame(width: QuickPanel.size.width, height: QuickPanel.size.height)
    }

    public func fill(_ text: String, bot: String?, files: [URL] = [], in store: AcornStore, sends: Bool) async {
        let message = quick.message
        if let bot { message.choose(bot) }
        message.use(store)
        for file in message.attached.list { message.attached.remove(file, store: store) }
        message.text = text
        message.selection = NSRange(location: text.utf16.count, length: 0)
        message.attach(files, in: store)
        while message.attached.reading > 0 { try? await Task.sleep(for: .milliseconds(20)) }
        if sends { message.send(store) }
    }
}

final class QuickPanel: NSPanel {
    static let size = CGSize(width: 680, height: 620)
    var onResign: () -> Void = {}
    var onBecomeKey: () -> Void = {}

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

    override func becomeKey() {
        super.becomeKey()
        onBecomeKey()
    }

    override func resignKey() {
        super.resignKey()
        if attachedSheet == nil { onResign() }
    }

    func place(_ place: QuickPlace) {
        switch place {
        case .beside(let area, let visible): setFrame(Self.frame(beside: area, in: visible), display: false)
        case .asBefore where NSScreen.screens.contains(where: { $0.frame.contains(frame) }): break
        case .asBefore, .underPointer:
            guard let screen = NSScreen.containing(NSEvent.mouseLocation) else { return }
            setFrame(Self.frame(in: screen.visibleFrame), display: false)
        }
    }

    static let gap: CGFloat = 12
    static let heightWhileWriting: CGFloat = 180

    static func frame(beside area: NSRect, in visible: NSRect) -> NSRect {
        let usual = frame(in: visible), w = usual.width, h = usual.height, written = min(heightWhileWriting, h)
        let topLefts = [NSPoint(x: area.maxX + gap, y: area.maxY), NSPoint(x: area.minX - gap - w, y: area.maxY),
                        NSPoint(x: area.minX, y: area.minY - gap), NSPoint(x: area.minX, y: area.maxY + gap + written)]
        let places = topLefts.map { p in
            NSRect(x: max(visible.minX, min(p.x, visible.maxX - w)), y: max(visible.minY, min(p.y, visible.maxY) - h), width: w, height: h)
        }
        func covered(_ place: NSRect) -> CGFloat {
            let shared = NSRect(x: place.minX, y: place.maxY - written, width: w, height: written).intersection(area)
            return shared.isNull ? 0 : shared.width * shared.height
        }
        guard let best = places.min(by: { covered($0) < covered($1) }), covered(best) < w * written else { return usual }
        return NSRect(x: best.minX.rounded(), y: best.minY.rounded(), width: w, height: h)
    }

    static func frame(in area: NSRect) -> NSRect {
        let h = min(size.height, area.height - 40), w = min(size.width, area.width - 40)
        let top = area.maxY - max(20, min(area.height * 0.2, area.height - h - 20))
        return NSRect(x: (area.midX - w / 2).rounded(), y: (top - h).rounded(), width: w, height: h)
    }
}
#endif
