import AcornKit
import SwiftUI
import UserNotifications
#if os(macOS)
import AppKit
#else
import UIKit
#endif

/// Whether the system lets Acorn show notifications (Settings › Notifications).
@MainActor
@Observable
public final class NotificationAccess {
    public enum Status: Sendable { case unknown, notAsked, denied, allowed }
    public private(set) var status: Status = .unknown
    /// A fixed status for pictures of the settings page (no system to ask).
    private let isPreview: Bool

    public init() { isPreview = false }

    public init(previewStatus: Status) {
        status = previewStatus
        isPreview = true
    }

    public func refresh() async {
        guard !isPreview else { return }
        let raw = await withCheckedContinuation { (cont: CheckedContinuation<UNAuthorizationStatus, Never>) in
            UNUserNotificationCenter.current().getNotificationSettings { cont.resume(returning: $0.authorizationStatus) }
        }
        switch raw {
        case .notDetermined: status = .notAsked
        case .denied: status = .denied
        case .authorized, .provisional, .ephemeral: status = .allowed
        @unknown default: status = .allowed
        }
    }

    /// Shows the system's question once; later calls only read the answer.
    public func request() async {
        guard !isPreview else { return }
        _ = try? await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge])
        await refresh()
    }

    public func requestIfNeeded() async {
        await refresh()
        if status == .notAsked { await request() }
    }

    /// Acorn's page in the system's notification settings.
    public func openSystemSettings() {
        #if os(macOS)
        let id = Bundle.main.bundleIdentifier ?? "app.acorn.mac"
        if let url = URL(string: "x-apple.systempreferences:com.apple.Notifications-Settings.extension?id=\(id)") {
            NSWorkspace.shared.open(url)
        }
        #else
        if let url = URL(string: UIApplication.openNotificationSettingsURLString) { UIApplication.shared.open(url) }
        #endif
    }
}

/// What a notification carries for the answer to it.
struct NotificationNote: Equatable, Sendable {
    var link: URL?
    var approvalId: String?
    /// The server it came from; nil for a call on this Mac.
    var account: String?

    init(link: URL?, approvalId: String? = nil, account: String? = nil) {
        self.link = link
        self.approvalId = approvalId
        self.account = account
    }

    nonisolated init(_ info: [AnyHashable: Any]) {
        link = (info["link"] as? String).flatMap(URL.init(string:))
        approvalId = info["approvalId"] as? String
        account = info["account"] as? String
    }

    var userInfo: [String: String] {
        ["link": link?.absoluteString, "approvalId": approvalId, "account": account].compactMapValues(\.self)
    }
}

/// Posts system notifications for the live events of the active server, as
/// `NotificationPolicy` decides, and keeps the Dock (or app icon) badge.
/// Works only while the app runs and is connected: there is no server push.
/// No timers and no polling: it reacts to events, to the app's selection
/// (Observation) and to the app becoming active.
@MainActor
public final class LocalNotifier: NSObject, UNUserNotificationCenterDelegate {
    public static let approvalCategory = "acorn.approval"
    /// High risk, on a device that asks for its owner: the yes is given in the app.
    static let riskyCategory = "acorn.approval-risky"
    static let allowAction = "acorn.allow-once"
    static let reviewAction = "acorn.review"
    static let denyAction = "acorn.deny"
    /// Set once the app asked for permission on its own (first launch with notifications).
    static let askedKey = "notifications.asked"

    public let access = NotificationAccess()
    /// The bot whose thread is on screen in the focused key window, or nil.
    public var focusedBotId: () -> String? = { nil }
    /// Opens a clicked notification's link (the Mac app also brings its window forward).
    public var openLink: ((URL) -> Void)?

    weak var app: AppModel?
    private weak var store: AcornStore?
    private var listener: UUID?
    private var policy = NotificationPolicy()
    /// What VoiceOver says about the chat on screen.
    private var announcements = AnnouncementPolicy()
    private(set) var prefs = NotificationPrefs.load()
    /// The call the user was asked about (Meetings/CallNotice.swift).
    var askedCall: DetectedCall?
    private var inboxCount = 0
    private var shownBadge: Int?
    private var observers: [NSObjectProtocol] = []

    public init(app: AppModel) {
        self.app = app
        super.init()
    }

    /// Call once at launch, before the app finishes launching, so that a
    /// click on a notification that launched the app reaches the delegate.
    public func start() {
        let center = UNUserNotificationCenter.current()
        center.delegate = self
        #if os(iOS)
        let allowOptions: UNNotificationActionOptions = [.authenticationRequired]
        #else
        let allowOptions: UNNotificationActionOptions = []
        #endif
        let allow = UNNotificationAction(identifier: Self.allowAction, title: String(localized: "Allow Once"), options: allowOptions)
        let deny = UNNotificationAction(identifier: Self.denyAction, title: String(localized: "Deny"), options: [.destructive])
        let review = UNNotificationAction(identifier: Self.reviewAction, title: String(localized: "Open to Allow…"), options: [.foreground])
        center.setNotificationCategories([UNNotificationCategory(identifier: Self.approvalCategory, actions: [allow, deny], intentIdentifiers: [], options: []),
                                          UNNotificationCategory(identifier: Self.riskyCategory, actions: [review, deny], intentIdentifiers: [], options: []), Self.callCategory])

        let nc = NotificationCenter.default
        observers.append(nc.addObserver(forName: UserDefaults.didChangeNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.prefsChanged() }
        })
        #if os(macOS)
        let becameActive = NSApplication.didBecomeActiveNotification
        observers.append(nc.addObserver(forName: NSWindow.didBecomeKeyNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.focusChanged() }
        })
        #else
        let becameActive = UIApplication.didBecomeActiveNotification
        #endif
        observers.append(nc.addObserver(forName: becameActive, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                guard let self else { return }
                self.focusChanged()
                Task { await self.access.refresh() }
            }
        })
        trackInboxCount()
        trackSelection()
        trackCall()
        askOnce()
    }

    /// Asks for the system's permission once, as the switch is on by default.
    /// Not during the setup: a question over the welcome page, before there is
    /// a bot that could notify, is easily refused. It comes when setup ends.
    func askOnce() {
        Task {
            if app?.isOnboarding == true || app?.store == nil {
                await access.refresh()
            } else if prefs.enabled, !UserDefaults.standard.bool(forKey: Self.askedKey) {
                UserDefaults.standard.set(true, forKey: Self.askedKey)
                await access.requestIfNeeded()
            } else {
                await access.refresh()
            }
        }
    }

    /// Follows a server's events (the active one).
    public func attach(_ store: AcornStore) {
        if let listener, let old = self.store { old.removeEventListener(listener) }
        self.store = store
        policy = NotificationPolicy()
        announcements = AnnouncementPolicy()
        listener = store.addLiveEventListener { [weak self] event, replayed in self?.handle(event, replayed: replayed) }
    }

    // MARK: Events

    private func handle(_ event: ServerEvent, replayed: Bool) {
        guard let store else { return }
        // Streamed text arrives many times a second: only collect it.
        if case .itemDelta = event {
            _ = policy.handle(event, NotificationPolicy.Context())
            _ = announcements.handle(event, NotificationPolicy.Context(), appIsActive: true)
            return
        }
        var ctx = NotificationPolicy.Context(
            now: Date(), replayed: replayed, focusedBotId: focusedBotId(), prefs: prefs,
            botName: { [weak store] id in store?.bot(id)?.name },
            botIdForThread: { [weak store] thread in store?.bots.first { $0.threadId == thread }?.id },
            groupForThread: { [weak store] thread in store?.group(threadId: thread).map { .init(id: $0.id, name: $0.name) } },
            taskForThread: { [weak store] thread in store?.task(threadId: thread)?.title })
        ctx.isMuted = { [weak store] id in store?.isMuted(id) ?? false }
        for a in announcements.handle(event, ctx, appIsActive: isActive) { Speak.now(a) }
        for action in policy.handle(event, ctx) {
            switch action {
            case .post(let alert): post(alert, account: store.account.id)
            case .remove(let ids):
                UNUserNotificationCenter.current().removeDeliveredNotifications(withIdentifiers: ids)
            }
        }
    }

    var isActive: Bool {
        #if os(macOS)
        NSApplication.shared.isActive
        #else
        UIApplication.shared.applicationState == .active
        #endif
    }

    private func post(_ alert: LocalAlert, account: String) {
        let content = UNMutableNotificationContent()
        let lock = app?.system?.lock
        if lock?.hidesOutside == true {
            content.title = "Acorn"
            content.body = alert.approvalId != nil ? String(localized: "A bot needs you.") : String(localized: "A bot has news.")
        } else {
            content.title = alert.title
            if let subtitle = alert.subtitle { content.subtitle = subtitle }
            content.body = alert.body
        }
        content.threadIdentifier = alert.botId
        content.targetContentIdentifier = alert.botId
        content.userInfo = NotificationNote(link: alert.link.url, approvalId: alert.approvalId, account: account).userInfo
        // With the app lock on, a decision needs the unlocked app.
        if alert.approvalId != nil, lock?.settings.isOn != true, app?.store?.mayApprove != false {
            content.categoryIdentifier = alert.isHighRisk && lock?.settings.confirmsRisky == true ? Self.riskyCategory : Self.approvalCategory
        }
        if prefs.sound { content.sound = .default }
        UNUserNotificationCenter.current().add(UNNotificationRequest(identifier: alert.id, content: content, trigger: nil))
    }

    /// The app lock hides content now: take away what the system still shows.
    public func hideContent() { UNUserNotificationCenter.current().removeAllDeliveredNotifications() }

    // MARK: Prefs, badge, focus

    private func prefsChanged() {
        let new = NotificationPrefs.load()
        guard new != prefs else { return }
        prefs = new
        applyBadge()
    }

    /// Re-registers itself on each change of the inbox count (or of the active store).
    private func trackInboxCount() {
        inboxCount = withObservationTracking { app?.store?.inboxCount ?? 0 } onChange: { [weak self] in
            Task { @MainActor in self?.trackInboxCount() }
        }
        applyBadge()
    }

    private func applyBadge() {
        let value = prefs.badge ? inboxCount : 0
        guard value != shownBadge else { return }
        shownBadge = value
        #if os(macOS)
        NSApplication.shared.dockTile.badgeLabel = value > 0 ? "\(value)" : nil
        #else
        UNUserNotificationCenter.current().setBadgeCount(value)
        #endif
    }

    private func trackSelection() {
        withObservationTracking {
            _ = app?.selection
            _ = app?.phonePath
            _ = app?.phoneTab
        } onChange: { [weak self] in
            Task { @MainActor in self?.trackSelection() }
        }
        focusChanged()
    }

    /// The user now looks at a bot's thread: its notifications are read.
    private func focusChanged() {
        guard let botId = focusedBotId() else { return }
        let center = UNUserNotificationCenter.current()
        center.getDeliveredNotifications { list in
            let ids = list.filter { $0.request.content.threadIdentifier == botId }.map(\.request.identifier)
            if !ids.isEmpty { UNUserNotificationCenter.current().removeDeliveredNotifications(withIdentifiers: ids) }
        }
    }

    // MARK: UNUserNotificationCenterDelegate

    // These two take the system's completion handler and are not `async`: Swift
    // calls the handler of a `nonisolated async` method on a background thread.
    // UIKit then takes its picture of the app there, which must happen on the
    // main thread, and stops the app: a tap opened Acorn and it closed at once.

    /// Also while the app is in front: the policy already left out the thread the user is reading.
    nonisolated public func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification,
                                                   withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void) {
        completionHandler([.banner, .list, .sound])
    }

    nonisolated public func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse,
                                                   withCompletionHandler completionHandler: @escaping () -> Void) {
        take(NotificationNote(response.notification.request.content.userInfo), action: response.actionIdentifier, done: completionHandler)
    }

    /// Does what the user chose, then calls `done` once, on the main thread.
    /// Not before: with no window open, the system may stop the app after it.
    nonisolated func take(_ note: NotificationNote, action: String, done: @escaping () -> Void) {
        // The system's handler is not marked Sendable. It is only called, once, on the main actor.
        nonisolated(unsafe) let done = done
        Task { @MainActor in
            await respond(to: note, action: action)
            done()
        }
    }

    func respond(to note: NotificationNote, action: String) async {
        switch action {
        case Self.allowAction, Self.denyAction:
            // Shown before the user turned the app lock, or the question for
            // high-risk requests, on.
            let settings = app?.system?.lock.settings
            let mayBeRisky = action == Self.allowAction && settings?.confirmsRisky == true && app?.store?.approvals.first { $0.id == note.approvalId }?.isHighRisk != false
            if settings?.isOn == true || mayBeRisky { open(note) } else { await decide(note, action == Self.allowAction ? .allowOnce : .deny) }
        case Self.takeNotesAction, Self.notNowAction: answerCall(take: action == Self.takeNotesAction)
        case UNNotificationDefaultActionIdentifier, Self.reviewAction: open(note)
        default: break
        }
    }

    /// Opens what the notification is about, on its own server.
    private func open(_ note: NotificationNote) {
        guard let app, let link = note.link else { return }
        guard let account = account(of: note) else { return isGone() }
        if app.store?.account.id != account.id { app.activate(account) }
        follow(link)
    }

    /// Answers on the server that asked. The window stays where it is, unless
    /// the answer failed: then it shows that server and the reason.
    private func decide(_ note: NotificationNote, _ decision: ApprovalDecision) async {
        guard let app, let id = note.approvalId else { return }
        guard let account = account(of: note) else { return isGone() }
        do {
            if let store = app.store, store.account.id == account.id {
                try await store.decide(approvalId: id, decision)
            } else {
                let api = APIClient(account: account, transport: app.transport)
                try await api.decide(approval: id, ApprovalDecisionRequest(decision))
            }
        } catch {
            // Decided meanwhile (in the app, on another device, expired): nothing to say.
            if AcornError.from(error).code == "already_decided" { return }
            if app.store?.account.id != account.id { app.activate(account) }
            app.store?.report(error)
        }
    }

    /// The sign-in for the server a notification came from, also when the
    /// device was paired with it again since. Nil: signed out of it.
    private func account(of note: NotificationNote) -> ServerAccount? {
        guard let id = note.account else { return app?.store?.account }
        return app?.accounts.first { id.hasPrefix($0.serverURL.absoluteString + "#") }
    }

    private func isGone() {
        follow(DeepLink.inbox.url)
        app?.notice = AppModel.Notice(text: String(localized: "This device is signed out of the server that sent this"), symbol: "bell.slash")
    }

    private func follow(_ link: URL) { if let openLink { openLink(link) } else { app?.handle(url: link) } }
}
