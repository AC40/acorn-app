import Foundation

extension HandoffData {
    /// The line of a brain switch: which option changed, or from which brain
    /// to which, and what the new one knows of the talk.
    public func label(
        text: String? = nil,
        sourceName: (Brain) -> String,
        modelName: (Brain) -> String?,
        modelOptions: [ModelOption] = []
    ) -> String {
        // A fallback says more: why, until when, and that it costs money.
        if mode == .fallback || mode == .fallbackEnd, let text, !text.isEmpty { return text }
        let carried = switch mode {
        case .native: String(localized: "same session")
        case .summary: String(localized: "context carried over")
        case .transcript: String(localized: "recent messages carried over")
        case .fallback: String(localized: "while it is out")
        case .fallbackEnd: String(localized: "back to its own brain")
        }
        let sameSource = fromBrain.sameSource(as: toBrain)
        if sameSource && fromBrain.model == toBrain.model {
            let name = modelName(toBrain) ?? sourceName(toBrain)
            let changes = Self.optionChanges(from: fromBrain.options, to: toBrain.options, known: modelOptions)
            if !changes.isEmpty {
                let line = "\(name) · \(changes.joined(separator: ", "))"
                return mode == .native ? line : "\(line) · \(carried)"
            }
            return "\(name) · \(carried)"
        }
        let from = sameSource ? (modelName(fromBrain) ?? sourceName(fromBrain)) : sourceName(fromBrain)
        let to = sameSource ? (modelName(toBrain) ?? sourceName(toBrain)) : sourceName(toBrain)
        if from == to { return "\(to) · \(carried)" }
        return String(localized: "Switched from \(from) to \(to) · \(carried)")
    }

    private static func optionChanges(from: [String: String]?, to: [String: String]?, known: [ModelOption]) -> [String] {
        let fromMap = from ?? [:], toMap = to ?? [:]
        let byId = Dictionary(known.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        let changed = Set(fromMap.keys).union(toMap.keys).filter { fromMap[$0] != toMap[$0] }
        var ordered: [String] = []
        var seen: Set<String> = []
        for opt in known where changed.contains(opt.id) && seen.insert(opt.id).inserted {
            ordered.append(opt.id)
        }
        ordered.append(contentsOf: changed.filter { !seen.contains($0) }.sorted())
        return ordered.map { key in
            let opt = byId[key]
            let name = opt?.name ?? BrainNames.prettify(key)
            let fallback = opt?.default.flatMap { $0.isEmpty ? nil : $0 }
            let oldVal = fromMap[key].flatMap { $0.isEmpty ? nil : $0 } ?? fallback
            let newVal = toMap[key].flatMap { $0.isEmpty ? nil : $0 } ?? fallback
            let newLabel = newVal.map { ModelOption.label($0) } ?? String(localized: "Default")
            if let oldVal, oldVal != newVal {
                return "\(name): \(ModelOption.label(oldVal)) → \(newLabel)"
            }
            return "\(name): \(newLabel)"
        }
    }
}
