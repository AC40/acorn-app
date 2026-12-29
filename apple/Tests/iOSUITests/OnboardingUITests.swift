import XCTest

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
        let mark = String(Int.random(in: 100_000...999_999))
        composer.typeText("Thanks Pip \(mark)")
        app.buttons["composer.send"].tap()
        let reply = app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS 'keep you posted' AND label CONTAINS %@", mark)).firstMatch
        let arrived = reply.waitForExistence(timeout: 15)
        attach(app, "07-reply")
        XCTAssertTrue(arrived, "The reply to this message should arrive")
    }

    func test4DictationStaysInsideTheMessageField() throws {
        let speech = FileManager.default.temporaryDirectory.appending(path: "acorn-made-up-speech.json")
        let madeUp = #"{"inputs":[{"id":"a","name":"Built-in Microphone"}],"systemInput":"a","permission":"granted","words":"please send the plan to Lena before noon","wordsPerSecond":4}"#
        try Data(madeUp.utf8).write(to: speech, options: .atomic)
        let app = XCUIApplication()
        app.launchArguments += ["--uitest-reset"]
        app.launchEnvironment["ACORN_SPEECH_STANDIN"] = speech.path
        app.launch()
        goToConnect(app)
        enter(app, server: stub, code: "123456")
        app.buttons["onboarding.connect"].tap()
        let finish = app.buttons["onboarding.finish"]
        XCTAssertTrue(finish.waitForExistence(timeout: 15))
        finish.tap()
        let pip = app.buttons["bot.pip"]
        XCTAssertTrue(pip.waitForExistence(timeout: 10))
        pip.tap()

        let field = app.descendants(matching: .any).matching(identifier: "composer.text").firstMatch
        let dictate = app.buttons["composer.dictate"], cancel = app.buttons["dictation.cancel"], done = app.buttons["dictation.done"]
        XCTAssertTrue(dictate.waitForExistence(timeout: 10))
        dictate.tap()
        XCTAssertTrue(done.waitForExistence(timeout: 5))
        wait(for: [expectation(for: NSPredicate(format: "value CONTAINS 'noon'"), evaluatedWith: field)], timeout: 15)
        attach(app, "08-dictation")
        XCTAssertGreaterThan(field.frame.width, app.frame.width * 0.8)
        for button in [cancel, done] {
            XCTAssertGreaterThan(button.frame.midY, field.frame.maxY)
            XCTAssertGreaterThanOrEqual(min(button.frame.width, button.frame.height), 44)
        }
        done.tap()
        let undo = app.buttons["dictation.undo"]
        XCTAssertTrue(undo.waitForExistence(timeout: 5))
        attach(app, "09-dictated")
        undo.tap()
        XCTAssertTrue(undo.waitForNonExistence(timeout: 5))
        XCTAssertTrue(app.buttons["composer.add"].waitForExistence(timeout: 5))
        attach(app, "10-undone")
    }
}
