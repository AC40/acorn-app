import CoreGraphics
import Testing

/// The rules themselves, on made-up elements.
@Suite("Accessibility rules")
struct AccessibilityRulesTests {
    private func button(_ label: String, value: String = "", x: CGFloat = 0, side: CGFloat = 44, enabled: Bool = true, parent: Int = 1) -> SpokenElement {
        SpokenElement(role: "AXButton", label: label, value: value, frame: CGRect(x: x, y: 0, width: side, height: side), isControl: true, isEnabled: enabled, parent: parent)
    }

    private func rules(_ all: [SpokenElement], touch: CGFloat? = nil, width: CGFloat? = nil) -> [AccessibilityRules.Rule] {
        AccessibilityRules.faults(in: all, touch: touch, width: width, isSymbol: { ["trash", "arrow.up.circle", "book"].contains($0) }).map(\.rule)
    }

    @Test func aGoodRowPasses() {
        #expect(rules([button("Edit"), button("Delete", x: 50), button("Edit", x: 100)], touch: 44, width: 150).isEmpty)
        #expect(rules([button("Color", value: "red"), button("Color", value: "blue", x: 50)]).isEmpty)
        #expect(rules([button("Open", parent: 1), button("Open", x: 50, parent: 2)]).isEmpty)
        let text = SpokenElement(role: "AXStaticText", label: "", value: "Codex", frame: CGRect(x: 40, y: 0, width: 9, height: 9), isControl: false, parent: 1)
        #expect(rules([button("Install", parent: 1), text, button("Install", x: 50, parent: 1)]).isEmpty)
    }

    @Test func eachFaultIsSeen() {
        #expect(rules([button(" ")]) == [.unnamed])
        #expect(rules([button("arrow.up.circle")]) == [.symbolName])
        #expect(rules([button("trash")]) == [.symbolName])
        #expect(rules([button("Open"), button("Open", x: 50)]) == [.sameName])
        var split = button("Go on", value: "1"); split.isSplit = true
        #expect(rules([split]) == [.splitSwitch])
        #expect(rules([button("Open", side: 0)]) == [.noSize])
        #expect(rules([button("Open", side: 30)], touch: 44) == [.small])
        #expect(rules([button("Open", side: 30, enabled: false)], touch: 44).isEmpty)
        #expect(rules([button("Open", x: 380)], width: 400) == [.cutOff])
        #expect(rules([SpokenElement(role: "AXUnknown", label: "What", frame: .zero, isControl: false, parent: 1)]) == [.noRole])
    }

    @Test func wordsAreNoSymbols() {
        #expect(rules([button("Trash"), button("report.pdf", x: 50), button("home-server", x: 100)]).isEmpty)
        #expect(rules([SpokenElement(role: "AXStaticText", label: "book", frame: .zero, isControl: false, parent: 1)]).isEmpty)
        #expect(rules([SpokenElement(role: "AXImage", label: "book", frame: .zero, isControl: false, parent: 1)]) == [.symbolName])
    }
}
