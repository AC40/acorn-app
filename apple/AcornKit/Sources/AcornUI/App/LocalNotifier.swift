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

/// Posts system notifications for the live events of the active server, as
/// `NotificationPolicy` decides, and keeps the Dock (or app icon) badge.
/// Works only while the app runs and is connected: there is no server push.
/// No timers and no polling: it reacts to events, to the app's selection
/// (Observation) and to the app becoming active.
@MainActor
public final class LocalNotifier: NSObject, UNUserNotificationCenterDelegate {
    public static let approvalCategory = "acorn.approval"
    static let allowAction = "acorn.allow-once"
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
        let allow = UNNotificationAction(identifier: Self.allowAction, title: "Allow Once", options: allowOptions)
        let deny = UNNotificationAction(identifier: Self.denyAction, title: "Deny", options: [.destructive])
        center.setNotificationCategories([UNNotificationCategory(identifier: Self.approvalCategory, actions: [allow, deny], intentIdentifiers: [], options: []), Self.callCategory])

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
        ctx.isSnoozed = { [weak store] id in store?.isSnoozed(id) ?? false }
        ctx.unread = { [weak store] id in store?.chat(id)?.unreadCount ?? 0 }
        ctx.chatName = { [weak store] id in store?.chat(id)?.name }
        ctx.isGroup = { [weak store] id in store?.group(id) != nil }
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
            content.body = alert.approvalId != nil ? "A bot needs you." : "A bot has news."
        } else {
            content.title = alert.title
            if let subtitle = alert.subtitle { content.subtitle = subtitle }
            content.body = alert.body
        }
        content.threadIdentifier = alert.botId
        content.targetContentIdentifier = alert.botId
        content.userInfo = ["link": alert.link.url.absoluteString, "approvalId": alert.approvalId ?? "", "account": account]
        // With the app lock on, a decision needs the unlocked app.
        if alert.approvalId != nil, lock?.settings.isOn != true { content.categoryIdentifier = Self.approvalCategory }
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

    /// Also while the app is in front: the policy already left out the thread the user is reading.
    nonisolated public func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification) async -> UNNotificationPresentationOptions {
        [.banner, .list, .sound]
    }

    nonisolated public func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse) async {
        let info = response.notification.request.content.userInfo
        let link = info["link"] as? String
        let approvalId = info["approvalId"] as? String
        let account = info["account"] as? String
        let action = response.actionIdentifier
        await respond(action: action, link: link, approvalId: approvalId, account: account)
    }

    private func respond(action: String, link: String?, approvalId: String?, account: String?) async {
        guard let app else { return }
        switch action {
        case Self.allowAction, Self.denyAction:
            // Shown before the user turned the app lock on.
            if app.system?.lock.settings.isOn == true {
                if let link, let url = URL(string: link) { if let openLink { openLink(url) } else { app.handle(url: url) } }
                return
            }
            guard let id = approvalId, !id.isEmpty, let store = app.store, account == nil || account == store.account.id else { return }
            do {
                try await store.decide(approvalId: id, action == Self.allowAction ? .allowOnce : .deny)
            } catch {
                // Decided meanwhile (in the app, on another device, expired): nothing to say.
                if AcornError.from(error).code != "already_decided" { store.report(error) }
            }
        case Self.takeNotesAction, Self.notNowAction: answerCall(take: action == Self.takeNotesAction)
        case UNNotificationDefaultActionIdentifier:
            guard let link, let url = URL(string: link) else { return }
            if let openLink { openLink(url) } else { app.handle(url: url) }
        default:
            break
        }
    }
}
