#if os(iOS)
import AcornKit
import ActivityKit
import UIKit

@MainActor
public final class WorkActivityController {
    public static let key = "liveActivity"
    private static let doneStays: TimeInterval = 10 * 60
    private var task = UIBackgroundTaskIdentifier.invalid
    private var state: WorkState?
    private var shown: WorkState?
    private var hides = false
    private var started: [String: Date] = [:]
    private var leaving: Set<String> = []
    private var renewing: Task<Void, Never>?
    private var lastChange: Task<Void, Never>?
    var isConnected: () -> Bool = { false }

    static var isOn: Bool { UserDefaults.standard.object(forKey: key) as? Bool ?? true }

    private var current: Activity<WorkActivityAttributes>? {
        Activity<WorkActivityAttributes>.activities.first { !leaving.contains($0.id) && ($0.activityState == .active || $0.activityState == .stale) }
    }

    /// Acorn goes out of sight. iOS allows a start only now, not later.
    func begin(_ g: Glance, hides: Bool) {
        note(g)
        let running = current
        guard Self.isOn, ActivityAuthorizationInfo().areActivitiesEnabled,
              let s = make(g, previous: running.map { state ?? $0.content.state }), running != nil || !s.isDone else { return }
        self.hides = hides
        state = s
        remove(Activity<WorkActivityAttributes>.activities.map(\.id).filter { $0 != running?.id })
        if let running { push(s, to: running.id) } else {
            shown = s.forActivity(hides: hides)
            _ = try? Activity.request(attributes: WorkActivityAttributes(accountId: g.accountId), content: content(s))
        }
        guard current != nil else { return }
        if task == .invalid { task = UIApplication.shared.beginBackgroundTask(withName: "Live Activity") { [weak self] in MainActor.assumeIsolated { self?.backgroundTimeIsOver() } } }
        renew()
    }

    func update(_ g: Glance, hides: Bool, isLast: Bool = false) {
        note(g)
        guard let current else { return }
        guard let s = make(g, previous: state ?? current.content.state) else { return end() }
        self.hides = hides
        state = s
        if s.isDone, isLast || task == .invalid { return close(current.id, s) }
        guard isLast || s.forActivity(hides: hides).differs(from: shown) else { return }
        push(s, to: current.id)
    }

    func end() {
        state = nil
        shown = nil
        remove(Activity<WorkActivityAttributes>.activities.map(\.id))
        release()
    }

    private func make(_ g: Glance, previous: WorkState?) -> WorkState? {
        WorkState.make(chats: g.chats, approvals: g.approvals, startedAt: { self.started[$0.id] }, previous: previous)
    }

    private func renew() {
        renewing?.cancel()
        renewing = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(WorkState.life / 3))
                guard !Task.isCancelled, let self, var s = self.state, let current = self.current, UIApplication.shared.applicationState != .active else { return }
                guard self.isConnected(), !s.isDone else { continue }
                s.seenAt = Date()
                self.state = s
                self.push(s, to: current.id)
            }
        }
    }

    private func backgroundTimeIsOver() {
        if let current, let state, state.isDone { close(current.id, state) } else { release() }
    }

    func changesArrived() async { await lastChange?.value }

    private func close(_ id: String, _ s: WorkState) {
        leaving.insert(id)
        state = nil
        shown = nil
        let c = content(s)
        change { await Self.end(id, with: c, .after(Date().addingTimeInterval(Self.doneStays))) }
        release()
    }

    private func push(_ s: WorkState, to id: String) {
        shown = s.forActivity(hides: hides)
        let c = content(s)
        change { await Self.update(id, with: c) }
    }

    private func remove(_ ids: [String]) {
        guard !ids.isEmpty else { return }
        leaving.formUnion(ids)
        change { for id in ids { await Self.end(id, with: nil, .immediate) } }
    }

    private func change(_ work: @escaping @Sendable () async -> Void) {
        let before = lastChange
        lastChange = Task {
            await before?.value
            await work()
        }
    }

    nonisolated private static func find(_ id: String) -> Activity<WorkActivityAttributes>? { Activity<WorkActivityAttributes>.activities.first { $0.id == id } }

    @concurrent nonisolated private static func update(_ id: String, with c: ActivityContent<WorkState>) async { await find(id)?.update(c) }

    @concurrent nonisolated private static func end(_ id: String, with c: ActivityContent<WorkState>?, _ policy: ActivityUIDismissalPolicy) async {
        await find(id)?.end(c, dismissalPolicy: policy)
    }

    private func content(_ s: WorkState) -> ActivityContent<WorkState> {
        ActivityContent(state: s.forActivity(hides: hides), staleDate: s.isDone ? nil : s.seenAt.addingTimeInterval(WorkState.life), relevanceScore: s.needsUser ? 100 : 50)
    }

    private func release() {
        renewing?.cancel()
        guard task != .invalid else { return }
        let id = task, changes = lastChange
        task = .invalid
        Task {
            await changes?.value
            UIApplication.shared.endBackgroundTask(id)
        }
    }

    private func note(_ g: Glance) {
        let busy = Set(g.chats.filter { $0.state == .working || $0.state == .waiting }.map(\.id))
        started = started.filter { busy.contains($0.key) }
        for id in busy where started[id] == nil { started[id] = Date() }
    }
}
#endif
