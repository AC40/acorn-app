#if os(macOS)
import AcornBlob
import AcornKit
import AppKit
import SwiftUI
import Testing
@testable import AcornUI

@MainActor
@Suite("Accessibility checks", .serialized, .alone)
struct AccessibilityChecks {
    struct Known: Hashable {
        var screen: String
        var rule: AccessibilityRules.Rule
        var label: String?
        var why: String

        func fits(_ screen: String, _ f: AccessibilityRules.Fault) -> Bool {
            screen.hasPrefix(self.screen) && f.rule == rule && (label.map { $0.isEmpty ? f.element.label.isEmpty : f.element.label.contains($0) } ?? true)
        }
    }

    static let known: [Known] = [
        Known(screen: "routine-editor", rule: .splitSwitch, label: nil, why: "The grouped form of the system keeps title and switch apart; VoiceOver knows the title of the switch"),
    ]

    private static var screens: [AcceptedPictures.Shot] {
        let pictured = Set(AcceptedPictures.shots.map(\.name))
        let settings = SettingsSection.visible.filter { $0 != .appLock && !pictured.contains("settings-\($0.rawValue)") }
        return AcceptedPictures.shots + settings.map { AcceptedPictures.section($0.rawValue, $0, []) }
            + BotSettingsSection.allCases.filter { $0 != .access }.map(AcceptedPictures.bot)
    }

    @Test func everyControlCanBeUsedWithVoiceOver() async throws {
        defer { Steady.leave() }
        Steady.settle(theme: .acorn)
        try await check(Self.screens.map { ($0, $0.size) }, named: "")
    }

    @Test func theLargestTextFits() async throws {
        defer { Steady.leave() }
        Steady.settle(theme: .acorn, textScale: TextScale.steps.last!)
        let narrow = Self.screens.filter { $0.name.hasPrefix("settings-") || ["files", "routines", "inbox", "approvals", "parts-list"].contains($0.name) }
        try await check(narrow.map { ($0, CGSize(width: 400, height: 900)) }, named: "large ", width: 400)
    }

    @Test func aSwitchWithItsTextIsOneStopThatCanBePressed() async throws {
        final class Box { var isOn = false }
        let box = Box()
        VoiceOverTree.wake()
        let window = Steady.window(Toggle(isOn: Binding(get: { box.isOn }, set: { box.isOn = $0 })) {
            VStack { Text("Go on"); Text("By itself") }
        }.toggleStyle(.switch).spokenAsOneSwitch(), size: CGSize(width: 300, height: 80), dark: false)
        await Snapshot.spin(0.3)
        func nodes(_ e: VoiceOverNode) -> [VoiceOverNode] { [e] + e.children.flatMap(nodes) }
        let found = nodes(VoiceOverNode(object: try #require(window.contentView))).filter { $0.role == .checkBox || $0.role == .staticText }
        #expect(found.count == 1 && found.first?.label == "Go on, By itself")
        #expect(found.first?.press() == true && box.isOn)
    }

    private func check(_ screens: [(AcceptedPictures.Shot, CGSize)], named prefix: String, width: CGFloat? = nil) async throws {
        let out = try Snapshot.output("accessibility")
        try FileManager.default.createDirectory(at: out, withIntermediateDirectories: true)
        VoiceOverTree.wake()
        var windows: [(name: String, window: Steady.Window)] = []
        for (shot, size) in screens { windows.append((prefix + shot.name, Steady.window(await shot.view(), size: size, dark: false))) }
        await Snapshot.spin(1)
        // The first question makes SwiftUI build the tree.
        for w in windows { _ = VoiceOverTree.elements(of: w.window) }
        await Snapshot.spin(0.3)
        var used: Set<Known> = []
        for w in windows {
            let elements = VoiceOverTree.elements(of: w.window)
            try elements.map(\.words).joined(separator: "\n").write(to: out.appendingPathComponent(w.name + ".txt"), atomically: true, encoding: .utf8)
            #expect(elements.contains { $0.isControl }, "\(w.name): VoiceOver finds no control at all")
            for fault in AccessibilityRules.faults(in: elements, width: width, isSymbol: { NSImage(systemSymbolName: $0, accessibilityDescription: nil) != nil }) {
                if let k = Self.known.first(where: { $0.fits(w.name, fault) }) { used.insert(k) } else { Issue.record("\(w.name): \(fault)") }
            }
            w.window.contentView = nil
        }
        for k in Self.known where k.screen.hasPrefix("large ") == !prefix.isEmpty && !used.contains(k) {
            Issue.record("“\(k.screen) \(k.rule.rawValue) \(k.label ?? "")” is good now. Take it off the list `known`.")
        }
    }
}

@MainActor
struct VoiceOverNode {
    let object: NSObject

    private func ask<T>(_ selector: String, _ get: (any NSAccessibilityProtocol) -> T?) -> T? {
        guard object.responds(to: Selector((selector))) else { return nil }
        return get(unsafeBitCast(object, to: (any NSAccessibilityProtocol).self))
    }

    private func text(_ selector: String) -> String? {
        guard object.responds(to: Selector((selector))), let answer = object.perform(Selector((selector)))?.takeUnretainedValue() else { return nil }
        return (answer as? String) ?? (answer as? NSAttributedString)?.string
    }

    var isElement: Bool { ask("isAccessibilityElement") { $0.isAccessibilityElement() } ?? false }
    var role: NSAccessibility.Role? { ask("accessibilityRole") { $0.accessibilityRole() } }
    var label: String? { text("accessibilityLabel") }
    var title: String? { text("accessibilityTitle") }
    var titleElement: VoiceOverNode? { ask("accessibilityTitleUIElement") { $0.accessibilityTitleUIElement() as? NSObject }.map(VoiceOverNode.init) }
    var isSwitch: Bool { ask("accessibilitySubrole") { $0.accessibilitySubrole() } == .switch }
    func press() -> Bool { ask("accessibilityPerformPress") { $0.accessibilityPerformPress() } ?? false }
    var help: String? { text("accessibilityHelp") }
    var placeholder: String? { text("accessibilityPlaceholderValue") }
    var value: String? { ask("accessibilityValue") { $0.accessibilityValue().map { "\($0)" } } }
    var frame: CGRect {
        let f = ask("accessibilityFrame") { $0.accessibilityFrame() } ?? .zero
        return [f.minX, f.minY, f.width, f.height].allSatisfy { $0.isFinite && abs($0) < 1_000_000 } ? f : .zero
    }
    var isSelected: Bool { ask("isAccessibilitySelected") { $0.isAccessibilitySelected() } ?? false }
    var isEnabled: Bool { ask("isAccessibilityEnabled") { $0.isAccessibilityEnabled() } ?? true }
    var children: [VoiceOverNode] { (ask("accessibilityChildren") { $0.accessibilityChildren() } ?? []).compactMap { $0 as? NSObject }.map(VoiceOverNode.init) }
}

@MainActor
enum VoiceOverTree {
    private static let controls: Set<NSAccessibility.Role> = [.button, .checkBox, .radioButton, .popUpButton, .menuButton, .textField, .textArea, .comboBox,
                                                              .slider, .incrementor, .link, .colorWell, .disclosureTriangle]

    static func wake() {
        (NSApplication.shared as NSObject).accessibilitySetValue(true, forAttribute: NSAccessibility.Attribute(rawValue: "AXEnhancedUserInterface"))
    }

    static func elements(of window: NSWindow) -> [SpokenElement] {
        var out: [SpokenElement] = [], groups = 0
        func walk(_ e: VoiceOverNode, parent: Int, depth: Int) {
            guard depth < 80 else { return }
            if e.isElement {
                let role = e.role, frame = e.frame
                let name = [e.label, e.title].compactMap { $0 }.first { !$0.isEmpty }
                let title = e.titleElement.flatMap { t in [t.label, t.value].compactMap { $0 }.first { !$0.isEmpty } }
                let isField = role == .textField || role == .textArea
                out.append(SpokenElement(role: role?.rawValue ?? "", label: name ?? title ?? (isField ? e.placeholder : nil) ?? "",
                                         value: e.value ?? "", help: e.help ?? "",
                                         frame: CGRect(x: frame.minX - window.frame.minX, y: window.frame.maxY - frame.maxY, width: frame.width, height: frame.height),
                                         isControl: (role.map(controls.contains) ?? false) && (e.object as? NSTextView)?.isEditable != false, isEnabled: e.isEnabled,
                                         isSplit: name == nil && title != nil && e.isSwitch, parent: parent))
            }
            // The system's own scroll bars and steppers have parts without a name.
            if e.role == .scrollBar || e.role == .incrementor { return }
            groups += 1
            let own = groups
            for child in e.children { walk(child, parent: own, depth: depth + 1) }
        }
        if let host = window.contentView { walk(VoiceOverNode(object: host), parent: 0, depth: 0) }
        return out
    }
}
#endif
