import XCTest

/// End-to-end onboarding against apple/Tools/stub-server.py (run it on the Mac first;
/// the simulator shares the Mac's network). Set ACORN_STUB to override the address.
final class OnboardingUITests: XCTestCase {
    var stub: String { ProcessInfo.processInfo.environment["ACORN_STUB"] ?? "127.0.0.1:7799" }

    override func setUp() {
        continueAfterFailure = false
    }

    private func launchSignedOut() -> XCUIApplication {
        let app = XCUIApplication()
        app.launchArguments += ["--uitest-reset"]
        app.launch()
        return app
    }

    private func goToConnect(_ app: XCUIApplication) {
        let start = app.buttons["onboarding.start"]
        XCTAssertTrue(start.waitForExistence(timeout: 10), "Welcome screen should show")
        attach(app, "01-welcome")
        start.tap()
        XCTAssertTrue(app.textFields["onboarding.server"].waitForExistence(timeout: 5))
    }

    private func enter(_ app: XCUIApplication, server: String, code: String) {
        let field = app.textFields["onboarding.server"]
        field.tap()
        field.typeText(server)
        let codeField = app.textFields["onboarding.code"]
        codeField.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).tap()
        codeField.typeText(code)
    }

    private func attach(_ app: XCUIApplication, _ name: String) {
        let shot = XCTAttachment(screenshot: app.screenshot())
        shot.name = name
        shot.lifetime = .keepAlways
        add(shot)
    }

    func test1WrongCodeShowsServerMessageAndHint() {
        let app = launchSignedOut()
        goToConnect(app)
        enter(app, server: stub, code: "000000")
        attach(app, "02-connect-filled")
        app.buttons["onboarding.connect"].tap()
        let message = app.staticTexts["That pairing code isn't valid."]
        XCTAssertTrue(message.waitForExistence(timeout: 10), "The server's message should show")
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS 'Codes expire after 10 minutes'")).firstMatch.exists,
                      "The server's hint should show")
        attach(app, "03-connect-error")
    }

    func test2UnreachableServerShowsHumanError() {
        let app = launchSignedOut()
        goToConnect(app)
        enter(app, server: "127.0.0.1:1", code: "123456")
        app.buttons["onboarding.connect"].tap()
        let error = app.descendants(matching: .any).matching(identifier: "error.message").firstMatch
        XCTAssertTrue(error.waitForExistence(timeout: 15), "A connection error should show")
    }

    func test3PairOpenBotAndChat() {
        let app = launchSignedOut()
        goToConnect(app)
        enter(app, server: stub, code: "123456")
        app.buttons["onboarding.connect"].tap()
        let finish = app.buttons["onboarding.finish"]
        XCTAssertTrue(finish.waitForExistence(timeout: 15), "A server that already has bots skips to the end")
        attach(app, "04-done")
        finish.tap()

        let pip = app.buttons["bot.pip"]
        XCTAssertTrue(pip.waitForExistence(timeout: 10), "The bot list should show Pip")
        attach(app, "05-bots")
        pip.tap()

        let composer = app.descendants(matching: .any).matching(identifier: "composer.text").firstMatch
        XCTAssertTrue(composer.waitForExistence(timeout: 10), "The composer should show")
        attach(app, "06-thread")
        composer.tap()
        // The stub keeps its threads, so the answer must name this message. Digits, because the keyboard corrects words.
        let mark = String(Int.random(in: 100_000...999_999))
        composer.typeText("Thanks Pip \(mark)")
        app.buttons["composer.send"].tap()
        let reply = app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS 'keep you posted' AND label CONTAINS %@", mark)).firstMatch
        let arrived = reply.waitForExistence(timeout: 15)
        attach(app, "07-reply")
        XCTAssertTrue(arrived, "The reply to this message should arrive")
    }
}
