import CoreGraphics
import Foundation

/// One element of a screen as VoiceOver finds it.
nonisolated struct SpokenElement: Sendable {
    /// The system's word for it: "AXButton" on the Mac, "button" on the iPhone.
    var role: String
    var label: String
    var value = ""
    /// The words of the pointer's hint. Not a label: VoiceOver reads it last, or not at all.
    var help = ""
    var frame: CGRect
    /// It can be pressed, typed in or changed.
    var isControl: Bool
    var isEnabled = true
    /// A switch whose name is an element of its own beside it.
    var isSplit = false
    /// The system draws it and decides where it answers.
    var isSystems = false
    /// What it lies in, to tell neighbours from elements of other groups.
    var parent: Int

    var words: String { "\(role) “\(label)”\(value.isEmpty ? "" : " = “\(value.prefix(30))”") at \(Int(frame.minX)),\(Int(frame.minY)) \(Int(frame.width))×\(Int(frame.height))" }
}

/// What must hold on every screen. Used by the Mac's tests
/// (`AccessibilityChecks`) and by the iPhone's (`AccessibilityUITests`).
nonisolated enum AccessibilityRules {
    enum Rule: String, Sendable {
        /// A control says what it is.
        case unnamed
        /// A switch that only says "1" or "0", with its name as a stop before it.
        case splitSwitch
        /// "arrow.up.circle" is not a name.
        case symbolName
        /// Two controls side by side with the same name do different things.
        case sameName
        /// VoiceOver stops there and cannot say what it is.
        case noRole
        /// A control nobody can see.
        case noSize
        /// Too small for a thumb.
        case small
        /// A part of it lies outside the page.
        case cutOff
    }

    struct Fault: Sendable, CustomStringConvertible {
        var rule: Rule
        var element: SpokenElement
        var description: String { "\(rule.rawValue): \(element.words)" }
    }

    /// Only a control or a picture is asked: a file may be called "book".
    static func isSymbolName(_ e: SpokenElement, isSymbol: (String) -> Bool) -> Bool {
        (e.isControl || e.role.lowercased().hasSuffix("image")) && e.label.wholeMatch(of: /[a-z0-9]+(\.[a-z0-9]+)*/) != nil && isSymbol(e.label)
    }

    /// - touch: the least side of a control, on a screen for fingers.
    /// - width: of the page, when nothing on it may stick out at a side.
    /// - isSymbol: whether the system has a picture with this name.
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
            // The value tells them apart, too: "Color, red" and "Color, blue".
            // So does a text between them.
            if let next = all[(i + 1)...].first(where: { $0.parent == e.parent }), next.isControl, !e.label.isEmpty,
               next.label == e.label, next.value == e.value, next.role == e.role, next.frame != e.frame {
                out.append(Fault(rule: .sameName, element: next))
            }
        }
        return out
    }
}
