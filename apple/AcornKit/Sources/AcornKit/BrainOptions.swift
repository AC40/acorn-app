import Foundation

extension Brain {
    public func setting(_ optionId: String, to value: String) -> Brain {
        var next = self
        next.options = (options ?? [:]).merging([optionId: value]) { $1 }
        return next
    }
}

extension ModelInfo {
    public func kept(_ old: [String: String]?) -> [String: String]? {
        let kept = (old ?? [:]).filter { kv in options.contains { $0.id == kv.key && $0.values.contains(kv.value) } }
        return kept.isEmpty ? nil : kept
    }
}

extension ModelOption {
    public static func label(_ value: String) -> String {
        switch value.lowercased() {
        case "xhigh", "x-high", "extra-high": return "X-High"
        case "true": return String(localized: "On")
        case "false": return String(localized: "Off")
        default: return value.capitalized
        }
    }

    public var switchValues: (off: String, on: String)? {
        let offWords: Set<String> = ["false", "off", "disabled", "no"], onWords: Set<String> = ["true", "on", "enabled", "yes"]
        guard values.count == 2, let off = values.first(where: { offWords.contains($0.lowercased()) }),
              let on = values.first(where: { onWords.contains($0.lowercased()) }) else { return nil }
        return (off, on)
    }
}

public struct BrainLevel: Sendable {
    public var option: ModelOption
    public var values: [String]
    public var automatic: String?
    public var index: Int?

    private static let scale = ["none", "off", "minimal", "min", "low", "medium", "med", "high", "xhigh", "x-high", "extra-high", "max", "maximum", "ultra"]
    private static let automaticWords: Set<String> = ["default", "auto", "automatic"]
    private static let levelIds: Set<String> = ["effort", "reasoning", "reasoning_effort", "reasoningeffort", "thinking", "thinking_level"]

    public init?(option: ModelOption, value: String?) {
        let automatic = option.values.first { Self.automaticWords.contains($0.lowercased()) }
        let steps = option.values.filter { $0 != automatic }
        let known = steps.allSatisfy { Self.scale.contains($0.lowercased()) }
        guard steps.count >= 3, known || Self.levelIds.contains(option.id.lowercased()) else { return nil }
        self.option = option
        self.automatic = automatic
        values = known ? steps.sorted { Self.scale.firstIndex(of: $0.lowercased())! < Self.scale.firstIndex(of: $1.lowercased())! } : steps
        let current = value ?? option.default ?? automatic
        index = current.flatMap { values.firstIndex(of: $0) }
    }

    public init?(brain: Brain, models: [ModelInfo]) {
        guard let model = models.first(where: { $0.id == brain.model }) else { return nil }
        for option in model.options {
            if let level = BrainLevel(option: option, value: brain.options?[option.id]) { self = level; return }
        }
        return nil
    }

    public static func stepped(_ brain: Brain, models: [ModelInfo], by delta: Int) -> Brain? {
        guard let level = BrainLevel(brain: brain, models: models) else { return nil }
        let to = (level.index ?? (delta > 0 ? -1 : level.values.count)) + delta
        guard level.values.indices.contains(to) else { return nil }
        return brain.setting(level.option.id, to: level.values[to])
    }
}
