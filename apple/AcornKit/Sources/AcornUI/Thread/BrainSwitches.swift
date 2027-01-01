import Foundation
import AcornKit

nonisolated public struct BrainSwitch: Hashable, Sendable {
    public var id: String
    public var itemIds: [String]
    public var lastSeq: Int
    public var data: HandoffData
    public var summary: String?

    init?(_ run: [Item]) {
        let handoffs = run.compactMap(\.brainSwitch)
        guard let first = handoffs.first, let last = handoffs.last, let end = run.last else { return nil }
        let lossy = handoffs.first { $0.mode != .native }
        if handoffs.count > 1, lossy == nil, first.fromBrain == last.toBrain { return nil }
        id = run.first { $0.brainSwitch != nil }?.id ?? end.id
        itemIds = run.map(\.id)
        lastSeq = end.seq
        data = HandoffData(fromBrain: first.fromBrain, toBrain: last.toBrain, mode: lossy?.mode ?? .native)
        summary = run.last { $0.isSwitchSummary }?.text
    }
}

nonisolated struct BrainSwitches {
    private var byId: [String: BrainSwitch] = [:]
    private var folded: Set<String> = []

    init(_ items: [Item]) {
        var run: [Item] = []
        func close(_ run: [Item], into byId: inout [String: BrainSwitch], _ folded: inout Set<String>) {
            guard !run.isEmpty else { return }
            folded.formUnion(run.map(\.id))
            if let change = BrainSwitch(run) {
                byId[change.id] = change
                folded.remove(change.id)
            }
        }
        for item in items {
            if item.brainSwitch != nil || item.isSwitchSummary {
                run.append(item)
            } else if !item.waitsOrWasTakenBack {
                close(run, into: &byId, &folded)
                run = []
            }
        }
        close(run, into: &byId, &folded)
    }

    func hides(_ item: Item) -> Bool { !folded.isEmpty && folded.contains(item.id) }
    func change(at item: Item) -> BrainSwitch? { byId.isEmpty ? nil : byId[item.id] }
}

private extension Item {
    nonisolated var brainSwitch: HandoffData? {
        guard kind == .handoff, case .handoff(let data) = payload, data.mode != .fallback, data.mode != .fallbackEnd else { return nil }
        return data
    }

    nonisolated var isSwitchSummary: Bool {
        guard kind == .compaction, case .compaction(let data) = payload else { return false }
        return data.reason == .switch
    }

    nonisolated var waitsOrWasTakenBack: Bool {
        switch kind {
        case .userMessage, .taskResults: status == .queued || status == .cancelled
        case .system: status == .cancelled
        default: false
        }
    }
}
