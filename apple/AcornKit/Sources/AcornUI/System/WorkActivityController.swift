#if os(iOS)
import AcornKit
import ActivityKit
import UIKit

/// Starts, updates and ends the Live Activity while bots work.
///
/// There is no push service, so iOS lets Acorn update it only while Acorn
/// still runs: a short time after it was left, longer while it reads an
/// answer aloud, and now and then when iOS wakes it.
@MainActor
public final class WorkActivityController {
    public static let key = "liveActivity"
    private var task = UIBackgroundTaskIdentifier.invalid
    private var state: WorkState?
    private var started: [String: Date] = [:]
    private var renewing: Task<Void, Never>?
    /// The server tells of every change now. Without that nobody knows whether the bot still works.
    var isConnected: () -> Bool = { false }

    static var isOn: Bool { UserDefaults.standard.object(forKey: key) as? Bool ?? true }

    private var current: Activity<WorkActivityAttributes>? { Activity<WorkActivityAttributes>.activities.first { $0.activityState == .active || $0.activityState == .stale } }

    /// Acorn goes out of sight. iOS allows a start only now, not later.
    func begin(_ g: Glance, hides: Bool) {
        note(g)
        guard Self.isOn, ActivityAuthorizationInfo().areActivitiesEnabled,
              let s = WorkState.make(chats: g.chats, approvals: g.approvals, startedAt: { self.started[$0.id] }, hides: hides) else { return }
        state = s
        if let current { push(s, to: current) } else {
            _ = try? Activity.request(attributes: WorkActivityAttributes(accountId: g.accountId), content: content(s))
        }
        guard current != nil else { return }
        // The time iOS gives an app that was left (about 30 seconds).
        if task == .invalid { task = UIApplication.shared.beginBackgroundTask(withName: "Live Activity") { [weak self] in MainActor.assumeIsolated { self?.release() } } }
        renew()
    }

    /// A fact from the server, while the app still runs.
    func update(_ g: Glance, hides: Bool, isLast: Bool = false) {
        note(g)
        guard let current else { return }
        guard let s = WorkState.make(chats: g.chats, approvals: g.approvals, startedAt: { self.started[$0.id] }, previous: state ?? current.content.state, hides: hides) else {
            finish(current)
            return
        }
        guard isLast || s.differs(from: state) else { return }
        state = s
        push(s, to: current)
    }

    /// Acorn is open again (or signed out): the app itself shows it all.
    func end() {
        release()
        state = nil
        let ids = Activity<WorkActivityAttributes>.activities.map(\.id)
        guard !ids.isEmpty else { return }
        Task { for id in ids { await Self.end(id, with: nil, .immediate) } }
    }

    /// While the connection is up, "working" stays true: say so before the
    /// state gets stale.
    private func renew() {
        renewing?.cancel()
        renewing = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(WorkState.life / 3))
                guard !Task.isCancelled, let self, var s = self.state, let current = self.current, UIApplication.shared.applicationState != .active else { return }
                guard self.isConnected() else { continue }
                s.seenAt = Date()
                self.state = s
                self.push(s, to: current)
            }
        }
    }

    private func finish(_ a: Activity<WorkActivityAttributes>) {
        guard var s = state ?? Optional(a.content.state), s.phase != .done else { return }
        s.phase = .done
        s.detail = nil
        s.approvalId = nil
        s.others = 0
        s.seenAt = Date()
        state = nil
        renewing?.cancel()
        let id = a.id
        Task {
            await Self.end(id, with: ActivityContent(state: s, staleDate: nil), .after(Date().addingTimeInterval(10 * 60)))
            self.release()
        }
    }

    private func push(_ s: WorkState, to a: Activity<WorkActivityAttributes>) {
        let c = content(s), id = a.id
        Task { await Self.update(id, with: c) }
    }

    // An `Activity` cannot be handed to another thread, its id can.
    nonisolated private static func find(_ id: String) -> Activity<WorkActivityAttributes>? { Activity<WorkActivityAttributes>.activities.first { $0.id == id } }

    @concurrent nonisolated private static func update(_ id: String, with c: ActivityContent<WorkState>) async { await find(id)?.update(c) }

    @concurrent nonisolated private static func end(_ id: String, with c: ActivityContent<WorkState>?, _ policy: ActivityUIDismissalPolicy) async {
        await find(id)?.end(c, dismissalPolicy: policy)
    }

    private func content(_ s: WorkState) -> ActivityContent<WorkState> {
        ActivityContent(state: s, staleDate: s.seenAt.addingTimeInterval(WorkState.life), relevanceScore: s.phase == .waiting ? 100 : 50)
    }

    private func release() {
        renewing?.cancel()
        guard task != .invalid else { return }
        UIApplication.shared.endBackgroundTask(task)
        task = .invalid
    }

    /// When each bot began to work, as this app saw it.
    private func note(_ g: Glance) {
        let busy = Set(g.chats.filter { $0.state == .working || $0.state == .waiting }.map(\.id))
        started = started.filter { busy.contains($0.key) }
        for id in busy where started[id] == nil { started[id] = Date() }
    }
}

extension WorkState {
    func differs(from o: WorkState?) -> Bool {
        guard var o else { return true }
        o.seenAt = seenAt
        return o != self
    }
}
#endif
