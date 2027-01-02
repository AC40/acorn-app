import AcornKit
import SwiftUI
import UserNotifications
#if os(macOS)
import AppKit
#else
import UIKit
#endif

@MainActor
@Observable
public final class NotificationAccess {
    public enum Status: Sendable { case unknown, notAsked, denied, allowed }
    public private(set) var status: Status = .unknown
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

    public func request() async {
        guard !isPreview else { return }
        _ = try? await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge])
        await refresh()
    }

    public func requestIfNeeded() async {
        await refresh()
        if status == .notAsked { await request() }
    }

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

struct NotificationNote: Equatable, Sendable {
    var link: URL?
    var approvalId: String?
    var canAllow: Bool
    var account: String?
    var reply: AlertReply?

    init(link: URL?, approvalId: String? = nil, canAllow: Bool = false, account: String? = nil, reply: AlertReply? = nil) {
        self.reply = reply
        self.link = link
        self.approvalId = approvalId
        self.canAllow = canAllow
        self.account = account
    }

    nonisolated init(_ info: [AnyHashable: Any]) {
        link = (info["link"] as? String).flatMap(URL.init(string:))
        approvalId = info["approvalId"] as? String
        canAllow = info["canAllow"] as? String == "yes"
        account = info["account"] as? String
        reply = (info["replyThread"] as? String).map {
            AlertReply(threadId: $0, questionId: info["replyQuestion"] as? String, groupItemId: info["replyItem"] as? String)
        }
    }

    var userInfo: [String: String] {
        ["link": link?.absoluteString, "approvalId": approvalId, "canAllow": canAllow ? "yes" : nil, "account": account,
         "replyThread": reply?.threadId, "replyQuestion": reply?.questionId, "replyItem": reply?.groupItemId].compactMapValues(\.self)
    }
}

@MainActor
public final class LocalNotifier: NSObject, UNUserNotificationCenterDelegate {
    public static let approvalCategory = "acorn.approval"
    static let openToAllowCategory = "acorn.approval-risky"
    static let allowAction = "acorn.allow-once"
    static let reviewAction = "acorn.review"
    static let denyAction = "acorn.deny"
    static let askedKey = "notifications.asked"

    public let access = NotificationAccess()
    public var focusedBotId: () -> String? = { nil }
    public var openLink: ((URL) -> Void)?
    var deliver: (UNNotificationRequest) -> Void = { UNUserNotificationCenter.current().add($0) }

    weak var app: AppModel?
    private weak var store: AcornStore?
    private var listener: UUID?
    private var policy = NotificationPolicy()
    private var announcements = AnnouncementPolicy()
    private(set) var prefs = NotificationPrefs.load()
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
                                          UNNotificationCategory(identifier: Self.openToAllowCategory, actions: [review, deny], intentIdentifiers: [], options: []), Self.callCategory, Self.replyCategory])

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

    public func attach(_ store: AcornStore) {
        if let listener, let old = self.store { old.removeEventListener(listener) }
        self.store = store
        policy = NotificationPolicy()
        announcements = AnnouncementPolicy()
        listener = store.addLiveEventListener { [weak self] event, replayed in self?.handle(event, replayed: replayed) }
    }

    private func handle(_ event: ServerEvent, replayed: Bool) {
        guard let store else { return }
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
        ctx.deviceId = store.deviceId
        ctx.isMuted = { [weak store, weak app] id in store?.isMuted(id) == true || app?.showsCall(with: id) == true }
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
        content.userInfo = NotificationNote(link: alert.link.url, approvalId: alert.approvalId, canAllow: alert.canAllow, account: account, reply: alert.reply).userInfo
        if let category = Self.answerButtons(for: alert, lock: lock?.settings, mayApprove: app?.store?.mayApprove != false) { content.categoryIdentifier = category }
        if let category = Self.replyField(for: alert, lock: lock?.settings, mayApprove: app?.store?.mayApprove != false) { content.categoryIdentifier = category }
        if prefs.sound { content.sound = .default }
        deliver(UNNotificationRequest(identifier: alert.id, content: content, trigger: nil))
    }

    private static var isTextHuge: Bool {
        #if os(iOS)
        UIApplication.shared.preferredContentSizeCategory.isAccessibilityCategory
        #else
        false
        #endif
    }

    static func answerButtons(for alert: LocalAlert, lock: AppLockSettings?, mayApprove: Bool, isTextHuge: Bool = LocalNotifier.isTextHuge) -> String? {
        guard alert.approvalId != nil, lock?.isOn != true, mayApprove else { return nil }
        return alert.canAllow && !isTextHuge ? approvalCategory : openToAllowCategory
    }

    public func hideContent() { UNUserNotificationCenter.current().removeAllDeliveredNotifications() }

    private func prefsChanged() {
        let new = NotificationPrefs.load()
        guard new != prefs else { return }
        prefs = new
        applyBadge()
    }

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

    private func focusChanged() {
        guard let botId = focusedBotId() else { return }
        let center = UNUserNotificationCenter.current()
        center.getDeliveredNotifications { list in
            let ids = list.filter { $0.request.content.threadIdentifier == botId }.map(\.request.identifier)
            if !ids.isEmpty { UNUserNotificationCenter.current().removeDeliveredNotifications(withIdentifiers: ids) }
        }
    }

    // These two take the system's completion handler and are not `async`: Swift
    // calls the handler of a `nonisolated async` method on a background thread.
    // UIKit then takes its picture of the app there, which must happen on the
    // main thread, and stops the app: a tap opened Acorn and it closed at once.

    nonisolated public func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification,
                                                   withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void) {
        completionHandler([.banner, .list, .sound])
    }

    nonisolated public func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse,
                                                   withCompletionHandler completionHandler: @escaping () -> Void) {
        take(NotificationNote(response.notification.request.content.userInfo), action: response.actionIdentifier,
             text: (response as? UNTextInputNotificationResponse)?.userText, done: completionHandler)
    }

    nonisolated func take(_ note: NotificationNote, action: String, text: String? = nil, done: @escaping () -> Void) {
        // The system's handler is not marked Sendable. It is only called, once, on the main actor.
        nonisolated(unsafe) let done = done
        Task { @MainActor in
            await respond(to: note, action: action, text: text)
            done()
        }
    }

    func respond(to note: NotificationNote, action: String, text: String? = nil) async {
        switch action {
        case Self.replyAction: await reply(text ?? "", to: note)
        case Self.allowAction, Self.denyAction:
            let settings = app?.system?.lock.settings
            let mayBeRisky = action == Self.allowAction && settings?.confirmsRisky == true && app?.store?.approvals.first { $0.id == note.approvalId }?.isHighRisk != false
            if settings?.isOn == true || mayBeRisky || action == Self.allowAction && !note.canAllow { open(note) } else { await decide(note, action == Self.allowAction ? .allowOnce : .deny) }
        case Self.takeNotesAction, Self.notNowAction: answerCall(take: action == Self.takeNotesAction)
        case UNNotificationDefaultActionIdentifier, Self.reviewAction: open(note)
        default: break
        }
    }

    private func open(_ note: NotificationNote) {
        guard let app, let link = note.link else { return }
        guard let account = account(of: note) else { return isGone() }
        if app.store?.account.id != account.id { app.activate(account) }
        follow(link)
    }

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
            if AcornError.from(error).code == "already_decided" { return }
            if app.store?.account.id != account.id { app.activate(account) }
            app.store?.report(error)
        }
    }

    func account(of note: NotificationNote) -> ServerAccount? {
        guard let id = note.account else { return app?.store?.account }
        return app?.accounts.first { id.hasPrefix($0.serverURL.absoluteString + "#") }
    }

    private func isGone() {
        follow(DeepLink.inbox.url)
        app?.notice = AppModel.Notice(text: String(localized: "This device is signed out of the server that sent this"), symbol: "bell.slash")
    }

    private func follow(_ link: URL) { if let openLink { openLink(link) } else { app?.handle(url: link) } }
}
