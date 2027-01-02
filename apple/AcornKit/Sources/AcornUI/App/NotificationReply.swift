import AcornKit
import Foundation
import UserNotifications

extension LocalNotifier {
    static let replyAction = "acorn.reply.send", replyCategoryId = "acorn.reply"

    static var replyCategory: UNNotificationCategory {
        #if os(iOS)
        let options: UNNotificationActionOptions = [.authenticationRequired]
        #else
        let options: UNNotificationActionOptions = []
        #endif
        return UNNotificationCategory(identifier: replyCategoryId, actions: [
            UNTextInputNotificationAction(identifier: replyAction, title: String(localized: "Reply"), options: options,
                                          textInputButtonTitle: String(localized: "Send"), textInputPlaceholder: String(localized: "Message")),
        ], intentIdentifiers: [], options: [])
    }

    static func replyField(for alert: LocalAlert, lock: AppLockSettings?, mayApprove: Bool) -> String? {
        guard let reply = alert.reply, alert.approvalId == nil, lock?.isOn != true, mayApprove || reply.questionId == nil else { return nil }
        return replyCategoryId
    }

    func reply(_ text: String, to note: NotificationNote) async {
        let text = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let app, let reply = note.reply, note.approvalId == nil, !text.isEmpty else { return }
        guard let account = account(of: note) else { return sayNotSent(text, note, String(localized: "This device is signed out of the server that sent this")) }
        let store = app.store?.account.id == account.id ? app.store : nil
        guard app.system?.lock.settings.isOn != true else {
            store?.keepAsDraft(text, threadId: reply.threadId)
            return sayNotSent(text, note, String(localized: "Open Acorn to send it."))
        }
        do {
            guard let store else { return try await APIClient(account: account, transport: app.transport).reply(text, with: reply) }
            if try await !store.reply(text, with: reply) { sayNotSent(text, note, String(localized: "It waits in the chat.")) }
        } catch {
            store?.keepAsDraft(text, threadId: reply.threadId)
            sayNotSent(text, note, AcornError.from(error).message)
        }
    }

    private func sayNotSent(_ text: String, _ note: NotificationNote, _ why: String) {
        let content = UNMutableNotificationContent()
        content.title = String(localized: "Your reply was not sent")
        content.body = app?.system?.lock.hidesOutside == true ? why : why + "\n" + String(localized: "“\(text)”")
        content.userInfo = NotificationNote(link: note.link, account: note.account).userInfo
        content.sound = .default
        deliver(UNNotificationRequest(identifier: "reply-not-sent." + UUID().uuidString, content: content, trigger: nil))
    }
}
