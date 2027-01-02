import SwiftUI

@Observable final class ApprovalStackModel {
    private(set) var open: String?
    private(set) var working: Set<String> = []
    private(set) var error: AcornError?
    private(set) var failures = 0
    var confirming = false
    var hiddenLines: [String: Int] = [:]
    private var gone: Set<String> = []
    private var seen: Set<String> = []

    func waiting(in requests: [ApprovalRequest]) -> [ApprovalRequest] {
        requests.filter { !gone.contains($0.id) && $0.state == .pending }.sorted { ($0.createdAt, $0.id) < ($1.createdAt, $1.id) }
    }

    func isUnread(_ a: ApprovalRequest) -> Bool { (hiddenLines[a.id] ?? 0) > 0 && !seen.contains(a.id) }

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

    func decide(_ list: [ApprovalRequest], _ decision: ApprovalDecision, confirm: ([ApprovalRequest]) async throws -> Void = { _ in }, send: (ApprovalRequest, ApprovalDecision) async throws -> Void) async {
        let list = list.filter { !working.contains($0.id) }
        working.formUnion(list.map(\.id))
        error = nil
        confirming = false
        if decision != .deny {
            do { try await confirm(list) } catch {
                let e = AcornError.from(error)
                if e.code != "cancelled" { self.error = e }
                working.subtract(list.map(\.id))
                return
            }
        }
        var failed: AcornError?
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
        if failed != nil { failures += 1 }
        if failed != nil { Haptics.error() } else if decision == .deny { Haptics.warning() } else { Haptics.success() }
    }
}
