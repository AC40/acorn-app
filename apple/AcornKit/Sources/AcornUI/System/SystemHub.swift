import AcornBlob
import AcornKit
import SwiftUI
import WidgetKit

public enum SpotlightNames: Equatable, Sendable {
    case nothing, all(Glance)
}

@MainActor
@Observable
public final class SystemHub {
    public let lock: AppLock
    public private(set) var waiting: [ShareItem] = []
    public private(set) var sending: Set<String> = []

    @ObservationIgnored public let space: SharedSpace
    @ObservationIgnored let shared: (any CredentialStore)?
    @ObservationIgnored let transport: any HTTPTransport
    @ObservationIgnored let files: any FileTransport
    @ObservationIgnored private weak var app: AppModel?
    @ObservationIgnored private var cover: LockCover?
    @ObservationIgnored private var publishing: Task<Void, Never>?
    @ObservationIgnored private var sendingAll: Task<Void, Never>?
    @ObservationIgnored private var lastGlance: Glance?
    @ObservationIgnored private var lastSettings: SharedSettings?
    @ObservationIgnored private var lastAccounts: [ServerAccount]?
    @ObservationIgnored private var observers: [NSObjectProtocol] = []
    #if os(iOS)
    @ObservationIgnored public let activity: WorkActivityController
    #endif
    @ObservationIgnored public var showInSpotlight: ((SpotlightNames) -> Void)?

    public init(space: SharedSpace = .current, shared: (any CredentialStore)? = SharedCredentialStore.current,
                authenticator: any Authenticator = DeviceAuthenticator(), transport: any HTTPTransport = URLSessionTransport(),
                files: any FileTransport = URLSessionFileTransport()) {
        self.space = space
        self.shared = shared
        self.transport = transport
        self.files = files
        lock = AppLock(space: space, authenticator: authenticator)
        #if os(iOS)
        activity = WorkActivityController()
        activity.isConnected = { [weak self] in self?.app?.realStore?.streamState == .connected }
        #endif
    }

    public var outbox: ShareOutbox { ShareOutbox(space: space) }
    private var sender: ShareSender { ShareSender(space: space, credentials: app?.credentials ?? shared, transport: transport, files: files) }

    public func start(app: AppModel, covers: Bool = true) {
        self.app = app
        app.system = self
        if covers {
            let c = LockCover(lock: lock)
            c.start()
            cover = c
            FilePreviewLoader.removeCopiesOfLastLaunch()
        }
        lock.onChange.append { [weak self] in self?.lockChanged() }
        let nc = NotificationCenter.default
        observers.append(nc.addObserver(forName: UserDefaults.didChangeNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.shareSettings() }
        })
        #if os(macOS)
        let active = NSApplication.didBecomeActiveNotification, inactive = NSApplication.didResignActiveNotification
        #else
        let active = UIApplication.didBecomeActiveNotification, inactive = UIApplication.willResignActiveNotification
        #endif
        observers.append(nc.addObserver(forName: active, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.becameActive() }
        })
        observers.append(nc.addObserver(forName: inactive, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.resigned() }
        })
        trackAccounts()
        trackGlance()
        trackConnection()
        refreshWaiting()
    }

    private func trackAccounts() {
        withObservationTracking {
            _ = app?.accounts
            _ = app?.signInProblem
            _ = app?.realStore?.account
        } onChange: { [weak self] in Task { @MainActor in self?.trackAccounts() } }
        guard let app else { return }
        if app.signInProblem == nil, app.accounts != lastAccounts {
            for old in lastAccounts ?? [] where !app.accounts.contains(where: { $0.id == old.id }) {
                if let new = app.accounts.first(where: { $0.serverURL == old.serverURL }) { outbox.hand(from: old.id, to: new.id) }
                else { outbox.removeAll(account: old.id) }
            }
            lastAccounts = app.accounts
            try? shared?.saveAccounts(app.accounts)
            refreshWaiting()
        }
        shareSettings()
    }

    private func shareSettings() {
        guard let app else { return }
        var s = space.settings
        s.activeAccount = app.realStore?.account.id
        s.theme = AcornTheme.stored.rawValue
        s.appearance = UserDefaults.standard.string(forKey: "appearance")
        #if os(macOS)
        s.textScale = TextScale.stored
        #endif
        s.lock = lock.settings
        guard s != lastSettings else { return }
        let accountChanged = s.activeAccount != lastSettings?.activeAccount
        lastSettings = s
        space.writeSettingsFromApp(s)
        if accountChanged {
            lastGlance = nil
            if app.realStore == nil {
                space.remove(.glance)
                space.remove(.chats)
                space.remove(.widgetAnswer)
                showInSpotlight?(.nothing)
                #if os(iOS)
                activity.end()
                #endif
            }
        }
        reloadWidgets()
    }

    private func lockChanged() {
        if lock.hidesOutside { removeContentReadableWithoutUnlock() }
        shareSettings()
        lastGlance = nil
        publish()
        reloadWidgets()
    }

    private func removeContentReadableWithoutUnlock() {
        space.remove(.glance)
        app?.notifier?.hideContent()
        showInSpotlight?(.nothing)
    }

    private func reloadWidgets() {
        guard space.isShared, Bundle.main.bundlePath.hasSuffix(".app") else { return }
        WidgetCenter.shared.reloadAllTimelines()
        ControlCenter.shared.reloadAllControls()
    }

    private func trackGlance() {
        withObservationTracking {
            _ = app?.realStore?.glance
            _ = app?.realStore?.hasLoaded
        } onChange: { [weak self] in Task { @MainActor in self?.trackGlance() } }
        guard publishing == nil else { return }
        publishing = Task { [weak self] in
            try? await Task.sleep(for: .seconds(1))
            self?.publishing = nil
            self?.publish()
        }
    }

    func publish(force: Bool = false) {
        guard let store = app?.realStore, store.hasLoaded, store.streamState == .connected else { return }
        let g = store.glance
        #if os(iOS)
        activity.update(g, hides: lock.hidesOutside)
        #endif
        guard force || !g.looksLike(lastGlance) else { return }
        let changed = !g.looksLike(lastGlance)
        lastGlance = g
        space.write(ShareChats(accountId: g.accountId, chats: g.chats.map(\.forPicker)), to: .chats)
        if lock.hidesOutside { return }
        space.write(g, to: .glance)
        if changed {
            showInSpotlight?(.all(g))
            reloadWidgets()
        }
    }

    private func becameActive() {
        #if os(iOS)
        activity.end()
        #endif
        refreshWaiting()
        sendWaiting()
    }

    private func resigned() {
        publish(force: true)
        #if os(iOS)
        if let g = app?.realStore?.glance, app?.realStore?.streamState == .connected { activity.begin(g, hides: lock.hidesOutside) }
        #endif
    }

    private func trackConnection() {
        let state = withObservationTracking { app?.realStore?.streamState } onChange: { [weak self] in Task { @MainActor in self?.trackConnection() } }
        if state == .connected { sendWaiting() }
    }

    public func refreshWaiting() {
        handOver()
        let items = outbox.items()
        if items != waiting { waiting = items }
    }

    private func handOver() {
        guard let store = app?.realStore else { return }
        for item in outbox.items() where item.isWaiting && item.accountId == store.account.id && !sending.contains(item.id) {
            guard let chat = store.chat(item.chatId) else { continue }
            if store.outbox.adopt(item.id, from: outbox, owner: chat.id, thread: store.thread(for: chat).threadId) { outbox.noteUse(of: chat.id) }
        }
    }

    public func sendWaiting() {
        guard sendingAll == nil, outbox.items().contains(where: \.isWaiting) else { return }
        sendingAll = Task { [weak self] in
            await self?.sendAll()
            self?.sendingAll = nil
        }
    }

    public func sendAll() async {
        outbox.tidy()
        refreshWaiting()
        for item in outbox.items() where item.isWaiting {
            guard case .waiting(let e)? = await send(item.id) else { continue }
            if e.isConnectivity || e.code == "cancelled" { break }
        }
    }

    @discardableResult
    public func send(_ id: String) async -> ShareSender.Outcome? {
        guard !sending.contains(id) else { return nil }
        sending.insert(id)
        let outcome = await sender.send(id)
        sending.remove(id)
        refreshWaiting()
        return outcome
    }

    public func discard(_ id: String) {
        outbox.remove(id)
        refreshWaiting()
    }

    #if os(iOS)

    public func refreshInBackground() async {
        await sendAll()
        await app?.realStore?.outbox.flush()
        if case .ready(let g, true) = await GlanceLoader(space: space, credentials: app?.credentials ?? shared).load() {
            activity.update(g, hides: lock.hidesOutside, isLast: true)
            await activity.changesArrived()
        }
        reloadWidgets()
    }
    #endif
}

extension GlanceChat {
    var forPicker: GlanceChat {
        GlanceChat(id: id, isGroup: isGroup, name: name, handle: handle, role: role, avatars: avatars, threadId: threadId, activeAt: activeAt, away: away)
    }
}
