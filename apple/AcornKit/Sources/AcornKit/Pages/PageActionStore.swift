import Foundation
import Observation

@MainActor @Observable
public final class PageActionStore {
    public enum Phase: Equatable {
        case loading, ready
        case failed(AcornError)
    }

    public let pageId: String
    public private(set) var phase = Phase.loading
    public private(set) var actions: [PageAction] = []
    public private(set) var problem: String?
    public var notice: PageNotice?

    @ObservationIgnored private let api: APIClient
    @ObservationIgnored private weak var store: AcornStore?
    @ObservationIgnored private var listener: UUID?
    @ObservationIgnored private var waiters: [CheckedContinuation<Void, Never>] = []

    public init(pageId: String, store: AcornStore) {
        self.pageId = pageId
        self.store = store
        api = store.api
    }

    public func start() async {
        if listener == nil { listener = store?.addEventListener { [weak self] e in self?.apply(e) } }
        await refresh()
    }

    public func stop() {
        if let listener { store?.removeEventListener(listener) }
        listener = nil
        wake()
    }

    public func action(label: String, kind: String, target: String) -> PageAction? {
        actions.first { $0.label == label && $0.kind == kind && $0.target == target } ?? actions.first { $0.label == label }
    }

    public func refresh() async {
        do {
            let list = try await api.pageActions(pageId)
            actions = list.actions
            problem = list.problem
            phase = .ready
            wake()
        } catch {
            if phase != .ready { phase = .failed(AcornError.from(error)) }
        }
    }

    func apply(_ event: ServerEvent) {
        switch event {
        case .pageAction(let run) where run.pageId == pageId:
            settle(run)
        case .pageUpdated(let p) where p.id == pageId:
            Task { await refresh() }
        case .routineUpdated, .routineDeleted:
            if !actions.isEmpty { Task { await refresh() } }
        case .hello, .resync:
            Task { await refresh() }
        default:
            break
        }
    }

    private func settle(_ run: PageActionRun) {
        guard let i = actions.firstIndex(where: { $0.key == run.key }) else { return }
        if let old = actions[i].run, old.id == run.id, old.state != .running, run.state == .running { return }
        actions[i].run = run
        actions[i].confirmed = true
        wake()
    }

    public func press(_ action: PageAction, confirm: Bool) async throws {
        settle(try await api.runPageAction(pageId, action.key, confirm: confirm))
    }

    func ended(_ key: String, within limit: Duration) async -> PageActionRun? {
        let end = ContinuousClock.now + limit
        let clock = Task { try? await Task.sleep(until: end); wake() }
        defer { clock.cancel() }
        while true {
            let run = actions.first { $0.key == key }?.run
            guard run?.state == .running, listener != nil, ContinuousClock.now < end else { return run }
            await withCheckedContinuation { waiters.append($0) }
        }
    }

    private func wake() {
        let all = waiters
        waiters = []
        for w in all { w.resume() }
    }
}

public struct PageNotice: Identifiable, Equatable {
    public enum Kind: Equatable { case info, failed }
    public let id = UUID()
    public var kind: Kind
    public var text: String

    public init(_ kind: Kind, _ text: String) {
        self.kind = kind
        self.text = text
    }
}
