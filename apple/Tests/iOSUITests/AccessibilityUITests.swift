import UIKit
import XCTest

@MainActor
final class AccessibilityUITests: XCTestCase {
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

    private func visit(_ app: XCUIApplication, _ look: (String) throws -> Void) throws {
        try look("bots")
        app.buttons["bot.pip"].tap()
        XCTAssertTrue(app.descendants(matching: .any)["composer.text"].firstMatch.waitForExistence(timeout: 10))
        try look("chat")
        app.navigationBars.buttons.firstMatch.tap()
        for tab in ["Inbox", "Library", "Settings"] {
            let button = app.tabBars.buttons[tab]
            for _ in 0..<6 where !button.exists { app.swipeDown() }
            XCTAssertTrue(button.waitForExistence(timeout: 10), tab)
            button.tap()
            try look(tab.lowercased())
            guard tab == "Library" else { continue }
            for page in ["routines", "files", "skills"] {
                let row = app.buttons["library.\(page)"]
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
            if e.elementType == .keyboard { return }
            if e.frame.isEmpty || screen.intersects(e.frame) {
                if let role = controls[e.elementType] {
                    out.append(SpokenElement(role: role, label: e.label.isEmpty ? e.placeholderValue ?? "" : e.label, value: e.value.map { "\($0)" } ?? "",
                                             frame: e.frame, isControl: true, isEnabled: e.isEnabled,
                                             isSystems: system || own.contains(e.elementType), parent: parent))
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
        Thread.sleep(forTimeInterval: 0.8)
        for f in AccessibilityRules.faults(in: try elements(of: app), touch: touch, width: width, isSymbol: { UIImage(systemName: $0) != nil }) {
            XCTFail("\(screen): \(f)")
        }
    }

    func testEveryControlIsNamedAndLargeEnough() throws {
        let app = try demo { try check($0, "welcome", touch: 44, width: nil) }
        try visit(app) { screen in
            try check(app, screen, touch: 44, width: nil)
            try app.performAccessibilityAudit(for: [.sufficientElementDescription, .trait]) { issue in
                XCTFail("\(screen): \(issue.compactDescription) \(issue.element?.debugDescription.prefix(200) ?? "")")
                return true
            }
        }
    }

    func testTapsBesideTheDrawingCount() throws {
        var app = try demo()
        app.buttons["bot.pip"].tap()
        let field = app.descendants(matching: .any)["composer.text"].firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 10))
        field.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 1)).withOffset(CGVector(dx: 0, dy: 8)).tap()
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 5), "A tap below the line should start typing")
        let brain = app.buttons["composer.brain"]
        brain.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.08)).tap()
        XCTAssertTrue(brain.waitForNonExistence(timeout: 5) || !brain.isHittable, "A tap above the chip should open the brains")
        app.swipeDown(velocity: .fast)
        app.terminate()

        app = try demo()
        XCTAssertTrue(app.tabBars.buttons["Library"].waitForExistence(timeout: 10))
        app.tabBars.buttons["Library"].tap()
        app.buttons["library.files"].tap()
        let place = app.buttons.matching(NSPredicate(format: "label BEGINSWITH 'Files of '")).firstMatch
        XCTAssertTrue(place.waitForExistence(timeout: 10))
        place.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.08)).tap()
        XCTAssertTrue(app.buttons["Shared"].waitForExistence(timeout: 5), "A tap in the row should open the menu")
    }

    func testTheMessageFieldOpensToTheWholeWidthAndClosesAgain() throws {
        let app = try demo()
        app.buttons["bot.pip"].tap()
        let field = app.descendants(matching: .any)["composer.text"].firstMatch
        let add = app.buttons["composer.add"], brain = app.buttons["composer.brain"]
        XCTAssertTrue(field.waitForExistence(timeout: 10))
        Thread.sleep(forTimeInterval: 1)
        let narrow = field.frame.width
        XCTAssertLessThan(abs(add.frame.midY - field.frame.midY), 6, "At rest, everything stands in one row")

        field.tap()
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 5))
        Thread.sleep(forTimeInterval: 1)
        XCTAssertGreaterThan(field.frame.width, app.frame.width * 0.8)
        XCTAssertGreaterThan(field.frame.width, narrow + 80)
        for button in [add, brain] { XCTAssertGreaterThan(button.frame.midY, field.frame.maxY, "The buttons stand below the text") }
        field.typeText("Two lines of text that show how much room there is for a message")
        XCTAssertTrue(app.buttons["composer.send"].firstMatch.waitForExistence(timeout: 5), "The keyboard stays while the field opens")
        XCTAssertEqual(app.buttons.matching(identifier: "composer.send").count, 1, "Only the visible button is Send")
        let send = app.buttons["composer.send"].firstMatch
        XCTAssertGreaterThan(send.frame.midY, field.frame.maxY)
        for button in [add, brain, send] {
            XCTAssertGreaterThanOrEqual(button.frame.width, 44, button.label)
            XCTAssertGreaterThanOrEqual(button.frame.height, 44, button.label)
        }

        send.tap()
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.3))
            .press(forDuration: 0.05, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.95)))
        XCTAssertTrue(app.keyboards.firstMatch.waitForNonExistence(timeout: 5))
        Thread.sleep(forTimeInterval: 1)
        XCTAssertLessThan(field.frame.width, app.frame.width * 0.8, "An empty field closes with the keyboard")
    }

    func testTheLargestTextFits() throws {
        let app = try demo(["-UIPreferredContentSizeCategoryName", UIContentSizeCategory.accessibilityExtraExtraExtraLarge.rawValue]) { try check($0, "large welcome", touch: nil, width: $0.frame.width) }
        try visit(app) { screen in try check(app, "large " + screen, touch: nil, width: app.frame.width) }
    }
}
