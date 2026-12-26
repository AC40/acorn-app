import AcornKit
import Foundation
import Observation
import UserNotifications

/// "A call started in Slack": the Mac's offer to take notes, for a user who
/// looks at the call and not at Acorn. In Acorn itself the strip asks.
extension LocalNotifier {
    static let takeNotesAction = "acorn.call.take", notNowAction = "acorn.call.no", callNotice = "acorn.call"

    static var callCategory: UNNotificationCategory {
        UNNotificationCategory(identifier: callNotice, actions: [
            UNNotificationAction(identifier: takeNotesAction, title: String(localized: "Take Notes"), options: []),
            UNNotificationAction(identifier: notNowAction, title: String(localized: "Not Now"), options: []),
        ], intentIdentifiers: [], options: [])
    }

    /// Follows the recorder; it registers itself again after each change.
    func trackCall() {
        let call = withObservationTracking { app?.recordings.recorder?.call } onChange: { [weak self] in
            Task { @MainActor in self?.trackCall() }
        }
        guard call != askedCall else { return }
        askedCall = call
        let center = UNUserNotificationCenter.current()
        center.removeDeliveredNotifications(withIdentifiers: [Self.callNotice])
        guard let call, prefs.enabled, !isActive, app?.recordings.isRecording == false else { return }
        let content = UNMutableNotificationContent()
        content.title = String(localized: "Call in \(call.app)")
        content.body = String(localized: "Take notes of it on this Mac?")
        content.categoryIdentifier = Self.callNotice
        content.userInfo = ["link": "acorn://meetings"]
        center.add(UNNotificationRequest(identifier: Self.callNotice, content: content, trigger: nil))
    }

    func answerCall(take: Bool) {
        guard let app, let call = app.recordings.recorder?.call else { return }
        if take { Task { await app.takeNotes(of: call) } } else { app.recordings.recorder?.dismissCall() }
    }
}
