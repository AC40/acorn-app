import UIKit
import XCTest

/// Holds the main screens of the iPhone to `AccessibilityRules`, with 44
/// points for each control, and asks the system's own audit. The app runs its
/// demo, so no server is needed. Command: see "Accessibility" in apple/README.md.
@MainActor
final class AccessibilityUITests: XCTestCase {
    struct Known: Hashable {
        /// The start of the screen's name; empty for every screen.
        var screen: String
        var rule: AccessibilityRules.Rule
        /// Words of the element's label; empty for one without a label.
        var label: String
        var why: String
    }

    /// Faults that stay for now. The list may only get shorter: an entry that
    /// nothing needs any more fails, too.
    static let known: [Known] = []

    private var used: Set<Known> = []

    private func demo(_ arguments: [String] = [], welcome: (XCUIApplication) throws -> Void = { _ in }) throws -> XCUIApplication {
        let app = XCUIApplication()
        app.launchArguments = ["--uitest-reset"] + arguments
        app.launch()
        let look = app.buttons["onboarding.demo"]
        XCTAssertTrue(look.waitForExistence(timeout: 20), "The way to the demo should show")
        try welcome(app)
        // The first tap after a fresh start can get lost.
        for _ in 0..<3 where !app.buttons["bot.pip"].exists {
            if look.exists { look.tap() }
            _ = app.buttons["bot.pip"].waitForExistence(timeout: 5)
        }
        XCTAssertTrue(app.buttons["bot.pip"].exists, "The demo should show its bots")
        return app
    }

    /// Every main screen, one after the other.
    private func visit(_ app: XCUIApplication, _ look: (String) throws -> Void) throws {
        try look("bots")
        app.buttons["bot.pip"].tap()
        XCTAssertTrue(app.descendants(matching: .any)["composer.text"].firstMatch.waitForExistence(timeout: 10))
        try look("chat")
        app.navigationBars.buttons.firstMatch.tap()
        for tab in ["Inbox", "Library", "Settings"] {
            let button = app.tabBars.buttons[tab]
            // The bar folds when a long page scrolls down.
            for _ in 0..<6 where !button.exists { app.swipeDown() }
            XCTAssertTrue(button.waitForExistence(timeout: 10), tab)
            button.tap()
            try look(tab.lowercased())
            guard tab == "Library" else { continue }
            for page in ["routines", "files", "skills"] {
                let row = app.buttons["library.\(page)"]
                // With the largest text the list is longer than the screen,
                // and only rows on the screen exist.
                _ = row.waitForExistence(timeout: 2)
                for _ in 0..<5 where !(row.exists && row.isHittable) { app.swipeUp() }
                guard row.exists else { XCTFail("No row for \(page)"); continue }
                row.tap()
                try look(page)
                app.navigationBars.buttons.firstMatch.tap()
            }
        }
    }

    private func elements(of app: XCUIApplication) throws -> [SpokenElement] {
        let controls: [XCUIElement.ElementType: String] = [.button: "button", .link: "link", .textField: "text field", .secureTextField: "text field", .textView: "text view",
                                                           .searchField: "search field", .switch: "switch", .slider: "slider", .stepper: "stepper", .popUpButton: "pop-up button"]
        // The system sets the size of the buttons in its bars (35 points high on
        // iOS 26) and of its switch (28). A link is a word in a sentence. A text field is the
        // line alone; the box around it answers, too, see `testTapsBesideTheDrawingCount`.
        let own: Set<XCUIElement.ElementType> = [.switch, .textField, .textView, .searchField, .link]
        var out: [SpokenElement] = [], groups = 0
        let screen = app.frame
        func walk(_ e: any XCUIElementSnapshot, parent: Int, system: Bool) {
            groups += 1
            let id = groups
            // The keyboard and what lies outside the screen are not ours to judge.
            if e.elementType == .keyboard { return }
            if e.frame.isEmpty || screen.intersects(e.frame) {
                if let role = controls[e.elementType] {
                    out.append(SpokenElement(role: role, label: e.label.isEmpty ? e.placeholderValue ?? "" : e.label, value: e.value.map { "\($0)" } ?? "",
                                             frame: e.frame, isControl: true, isEnabled: e.isEnabled,
                                             isSystems: system || own.contains(e.elementType), parent: parent))
                    // What lies in a button belongs to it.
                    if e.elementType == .button || e.elementType == .switch { return }
                } else if e.elementType == .image || e.elementType == .staticText {
                    out.append(SpokenElement(role: e.elementType == .image ? "image" : "text", label: e.label, frame: e.frame, isControl: false, parent: parent))
                }
            }
            let inside = system || e.elementType == .navigationBar || e.elementType == .segmentedControl
            for child in e.children { walk(child, parent: id, system: inside) }
        }
        walk(try app.snapshot(), parent: 0, system: false)
        return out
    }

    private func check(_ app: XCUIApplication, _ screen: String, touch: CGFloat?, width: CGFloat?) throws {
        // The last animation of a page ends.
        Thread.sleep(forTimeInterval: 0.8)
        for f in AccessibilityRules.faults(in: try elements(of: app), touch: touch, width: width, isSymbol: { UIImage(systemName: $0) != nil }) {
            if let k = Self.known.first(where: { screen.hasPrefix($0.screen) && $0.rule == f.rule && ($0.label.isEmpty ? f.element.label.isEmpty : f.element.label.contains($0.label)) }) {
                used.insert(k)
            } else {
                XCTFail("\(screen): \(f)")
            }
        }
    }

    private func endOfList(large: Bool) {
        for k in Self.known where k.screen.hasPrefix("large ") == large && !used.contains(k) {
            XCTFail("“\(k.screen) \(k.rule.rawValue) \(k.label)” is good now. Take it off the list `known`.")
        }
    }

    func testEveryControlIsNamedAndLargeEnough() throws {
        let app = try demo { try check($0, "welcome", touch: 44, width: nil) }
        try visit(app) { screen in
            try check(app, screen, touch: 44, width: nil)
            // Contrast is not asked here: `ThemeContrastTests` calculates it for every look.
            try app.performAccessibilityAudit(for: [.sufficientElementDescription, .trait]) { issue in
                XCTFail("\(screen): \(issue.compactDescription) \(issue.element?.debugDescription.prefix(200) ?? "")")
                return true
            }
        }
        endOfList(large: false)
    }

    /// The area that `fingerSized`, `fingerMenu` and `typesWhenTapped` promise is really there.
    func testTapsBesideTheDrawingCount() throws {
        var app = try demo()
        app.buttons["bot.pip"].tap()
        let field = app.descendants(matching: .any)["composer.text"].firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 10))
        field.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 1)).withOffset(CGVector(dx: 0, dy: 8)).tap()
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 5), "A tap below the line should start typing")
        // A button: 6 points above the box that is drawn. The frame has the 44.
        let brain = app.buttons["composer.brain"]
        brain.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.08)).tap()
        XCTAssertTrue(brain.waitForNonExistence(timeout: 5) || !brain.isHittable, "A tap above the chip should open the brains")
        app.swipeDown(velocity: .fast)
        app.terminate()

        app = try demo()
        XCTAssertTrue(app.tabBars.buttons["Library"].waitForExistence(timeout: 10))
        app.tabBars.buttons["Library"].tap()
        app.buttons["library.files"].tap()
        // A menu: anywhere in its row, not only on the words at the left.
        let place = app.buttons.matching(NSPredicate(format: "label BEGINSWITH 'Files of '")).firstMatch
        XCTAssertTrue(place.waitForExistence(timeout: 10))
        place.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.08)).tap()
        XCTAssertTrue(app.buttons["Shared"].waitForExistence(timeout: 5), "A tap in the row should open the menu")
    }

    func testTheLargestTextFits() throws {
        let app = try demo(["-UIPreferredContentSizeCategoryName", UIContentSizeCategory.accessibilityExtraExtraExtraLarge.rawValue]) { try check($0, "large welcome", touch: nil, width: $0.frame.width) }
        try visit(app) { screen in try check(app, "large " + screen, touch: nil, width: app.frame.width) }
        endOfList(large: true)
    }
}
