#if os(macOS)
import AcornBlob
import AcornKit
import AppKit
import SwiftUI
import Testing
@testable import AcornUI

/// Walks through what VoiceOver finds on the main screens and holds it to
/// `AccessibilityRules`. The iPhone's screens have their own check with the
/// size for a thumb: `AccessibilityUITests`.
///
/// It needs a program of its own, as `AcceptedPictures` does. What it found is
/// written to `$ACORN_SNAPSHOT_DIR/macos/accessibility/<screen>.txt`.
@MainActor
@Suite("Accessibility checks", .serialized)
struct AccessibilityChecks {
    struct Known: Hashable {
        /// The start of the screen's name; empty for every screen.
        var screen: String
        var rule: AccessibilityRules.Rule
        /// Words of the element's label; empty for one without a label, nil for every one.
        var label: String?
        var why: String

        func fits(_ screen: String, _ f: AccessibilityRules.Fault) -> Bool {
            screen.hasPrefix(self.screen) && f.rule == rule && (label.map { $0.isEmpty ? f.element.label.isEmpty : f.element.label.contains($0) } ?? true)
        }
    }

    /// Faults that stay for now. The list may only get shorter: an entry that
    /// nothing needs any more fails, too.
    static let known: [Known] = [
        Known(screen: "routine-editor", rule: .splitSwitch, label: nil, why: "The grouped form of the system keeps title and switch apart; VoiceOver knows the title of the switch"),
        Known(screen: "large settings-about", rule: .noSize, label: "Licenses", why: "At this width SwiftUI reports no place for the second link of this text"),
    ]

    /// The screens of the accepted pictures, and pages that have no picture.
    private static var screens: [AcceptedPictures.Shot] {
        let pictured = Set(AcceptedPictures.shots.map(\.name))
        // Without the lock of a real device its page has nothing to press.
        let settings = SettingsSection.visible.filter { $0 != .appLock && !pictured.contains("settings-\($0.rawValue)") }
        return AcceptedPictures.shots + settings.map { AcceptedPictures.section($0.rawValue, $0, []) }
            + BotSettingsSection.allCases.filter { $0 != .access }.map(AcceptedPictures.bot)
    }

    @Test func everyControlCanBeUsedWithVoiceOver() async throws {
        guard Steady.isAlone else { return }
        defer { Steady.leave() }
        Steady.settle(theme: .acorn)
        try await check(Self.screens.map { ($0, $0.size) }, named: "")
    }

    /// The largest text on the narrowest page: nothing that can be pressed
    /// sticks out at a side.
    @Test func theLargestTextFits() async throws {
        guard Steady.isAlone else { return }
        defer { Steady.leave() }
        Steady.settle(theme: .acorn, textScale: TextScale.steps.last!)
        let narrow = Self.screens.filter { $0.name.hasPrefix("settings-") || ["files", "routines", "inbox", "approvals", "parts-list"].contains($0.name) }
        try await check(narrow.map { ($0, CGSize(width: 400, height: 900)) }, named: "large ", width: 400)
    }

    @Test func aSwitchWithItsTextIsOneStopThatCanBePressed() async throws {
        guard Steady.isAlone else { return }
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

/// One object of the accessibility tree. The nodes of SwiftUI answer the same
/// questions as `NSAccessibilityProtocol` without conforming to it, so each
/// question is asked only of an object that knows it.
@MainActor
struct VoiceOverNode {
    let object: NSObject

    private func ask<T>(_ selector: String, _ get: (any NSAccessibilityProtocol) -> T?) -> T? {
        guard object.responds(to: Selector((selector))) else { return nil }
        return get(unsafeBitCast(object, to: (any NSAccessibilityProtocol).self))
    }

    var isElement: Bool { ask("isAccessibilityElement") { $0.isAccessibilityElement() } ?? false }
    var role: NSAccessibility.Role? { ask("accessibilityRole") { $0.accessibilityRole() } }
    var label: String? { ask("accessibilityLabel") { $0.accessibilityLabel() } }
    var title: String? { ask("accessibilityTitle") { $0.accessibilityTitle() } }
    /// The text beside a control that names it.
    var titleElement: VoiceOverNode? { ask("accessibilityTitleUIElement") { $0.accessibilityTitleUIElement() as? NSObject }.map(VoiceOverNode.init) }
    var isSwitch: Bool { ask("accessibilitySubrole") { $0.accessibilitySubrole() } == .switch }
    func press() -> Bool { ask("accessibilityPerformPress") { $0.accessibilityPerformPress() } ?? false }
    var help: String? { ask("accessibilityHelp") { $0.accessibilityHelp() } }
    var placeholder: String? { ask("accessibilityPlaceholderValue") { $0.accessibilityPlaceholderValue() } }
    var value: String? { ask("accessibilityValue") { $0.accessibilityValue().map { "\($0)" } } }
    /// Zero for an element without a place: some answer with an endless frame.
    var frame: CGRect {
        let f = ask("accessibilityFrame") { $0.accessibilityFrame() } ?? .zero
        return [f.minX, f.minY, f.width, f.height].allSatisfy { $0.isFinite && abs($0) < 1_000_000 } ? f : .zero
    }
    var isEnabled: Bool { ask("isAccessibilityEnabled") { $0.isAccessibilityEnabled() } ?? true }
    var children: [VoiceOverNode] { (ask("accessibilityChildren") { $0.accessibilityChildren() } ?? []).compactMap { $0 as? NSObject }.map(VoiceOverNode.init) }
}

/// The elements of a window in the order VoiceOver goes through them.
@MainActor
enum VoiceOverTree {
    private static let controls: Set<NSAccessibility.Role> = [.button, .checkBox, .radioButton, .popUpButton, .menuButton, .textField, .textArea, .comboBox,
                                                              .slider, .incrementor, .link, .colorWell, .disclosureTriangle]

    /// SwiftUI builds the tree only for a program that is being read. This says
    /// so to this program alone, and changes no setting of the Mac.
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
