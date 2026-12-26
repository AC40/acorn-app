import SwiftUI

/// What is open, read and decided in a stack of requests. Nobody allows what
/// they could not read: a request whose preview was cut has to be opened first,
/// and "Allow all" warns about it.
@Observable final class ApprovalStackModel {
    private(set) var open: String?
    private(set) var working: Set<String> = []
    private(set) var error: AcornError?
    /// "Allow all" waits for a second click, because of the warning.
    var confirming = false
    /// Lines of a preview that do not fit in its row.
    var hiddenLines: [String: Int] = [:]
    /// Decided here; the list of the page may still hold them.
    private var gone: Set<String> = []
    /// Requests whose whole text was on screen.
    private var seen: Set<String> = []

    /// The oldest first, in the thread and in the Inbox alike.
    func waiting(in requests: [ApprovalRequest]) -> [ApprovalRequest] {
        requests.filter { !gone.contains($0.id) && $0.state == .pending }.sorted { ($0.createdAt, $0.id) < ($1.createdAt, $1.id) }
    }

    func isUnread(_ a: ApprovalRequest) -> Bool { (hiddenLines[a.id] ?? 0) > 0 && !seen.contains(a.id) }

    /// What to know before "Allow all"; nil when one click is enough.
    func warning(_ list: [ApprovalRequest]) -> String? {
        let unread = list.count(where: isUnread)
        return [ApprovalMix.warning(list), unread == 0 ? nil : unread == 1 ? String(localized: "You have not read all of one request.") : String(localized: "You have not read all of \(unread) requests.")]
            .compactMap { $0 }.joined(separator: " ").nonEmpty
    }

    func toggle(_ a: ApprovalRequest) {
        let opening = open != a.id
        Motion.toggle(opening: opening) { open = opening ? a.id : nil }
        if opening { seen.insert(a.id) }
    }

    func hide(_ id: String) {
        Motion.toggle(opening: false) {
            gone.insert(id)
            if open == id { open = nil }
        }
    }

    /// Only the requests the user saw: one that arrives meanwhile stays.
    /// - confirm: asks the owner of the device, once for all of them.
    func decide(_ list: [ApprovalRequest], _ decision: ApprovalDecision, confirm: ([ApprovalRequest]) async throws -> Void = { _ in }, send: (ApprovalRequest, ApprovalDecision) async throws -> Void) async {
        let list = list.filter { !working.contains($0.id) }
        working.formUnion(list.map(\.id))
        error = nil
        confirming = false
        if decision != .deny {
            do { try await confirm(list) } catch {
                let e = AcornError.from(error)
                // The user closed the question: all is as it was.
                if e.code != "cancelled" { self.error = e }
                working.subtract(list.map(\.id))
                return
            }
        }
        var failed: AcornError?
        // One after the other: the bot gets the answers in the order it asked.
        for a in list {
            do {
                try await send(a, decision)
                hide(a.id)
            } catch {
                let e = AcornError.from(error)
                if e.code == "already_decided" { hide(a.id) } else { failed = failed ?? e }
            }
            working.remove(a.id)
        }
        error = failed
        if failed != nil { Haptics.error() } else if decision == .deny { Haptics.warning() } else { Haptics.success() }
    }
}
