import CoreGraphics
import Foundation

nonisolated struct SpokenElement: Sendable {
    var role: String
    var label: String
    var value = ""
    var help = ""
    var frame: CGRect
    var isControl: Bool
    var isEnabled = true
    var isSplit = false
    var isSystems = false
    var parent: Int

    var words: String { "\(role) “\(label)”\(value.isEmpty ? "" : " = “\(value.prefix(30))”") at \(Int(frame.minX)),\(Int(frame.minY)) \(Int(frame.width))×\(Int(frame.height))" }
}

nonisolated enum AccessibilityRules {
    enum Rule: String, Sendable {
        case unnamed
        case splitSwitch
        case symbolName
        case sameName
        case noRole
        case noSize
        case small
        case cutOff
    }

    struct Fault: Sendable, CustomStringConvertible {
        var rule: Rule
        var element: SpokenElement
        var description: String { "\(rule.rawValue): \(element.words)" }
    }

    static func isSymbolName(_ e: SpokenElement, isSymbol: (String) -> Bool) -> Bool {
        (e.isControl || e.role.lowercased().hasSuffix("image")) && e.label.wholeMatch(of: /[a-z0-9]+(\.[a-z0-9]+)*/) != nil && isSymbol(e.label)
    }

    static func faults(in all: [SpokenElement], touch: CGFloat? = nil, width: CGFloat? = nil, isSymbol: (String) -> Bool) -> [Fault] {
        var out: [Fault] = []
        for (i, e) in all.enumerated() {
            if e.role.isEmpty || e.role == "AXUnknown" { out.append(Fault(rule: .noRole, element: e)) }
            if isSymbolName(e, isSymbol: isSymbol) { out.append(Fault(rule: .symbolName, element: e)) }
            guard e.isControl else { continue }
            if e.label.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { out.append(Fault(rule: .unnamed, element: e)) }
            if e.isSplit { out.append(Fault(rule: .splitSwitch, element: e)) }
            if e.frame.width < 1 || e.frame.height < 1 { out.append(Fault(rule: .noSize, element: e)); continue }
            if let touch, e.isEnabled, !e.isSystems, min(e.frame.width, e.frame.height) < touch - 0.5 { out.append(Fault(rule: .small, element: e)) }
            if let width, e.frame.minX < -1 || e.frame.maxX > width + 1 { out.append(Fault(rule: .cutOff, element: e)) }
            if let next = all[(i + 1)...].first(where: { $0.parent == e.parent }), next.isControl, !e.label.isEmpty,
               next.label == e.label, next.value == e.value, next.role == e.role, next.frame != e.frame {
                out.append(Fault(rule: .sameName, element: next))
            }
        }
        return out
    }
}
