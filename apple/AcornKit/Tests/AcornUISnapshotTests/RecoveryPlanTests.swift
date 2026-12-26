import AcornFixtures
import Foundation
import Testing
@testable import AcornKit
@testable import AcornUI

@Suite("What a failed turn needs")
struct RecoveryPlanTests {
    private let now = Date(timeIntervalSince1970: 1_800_000_000)

    private func plan(_ cause: String, source: String = "agent", canRetry: Bool = true, message: String = "It failed.", _ change: (inout RecoveryPlan) -> Void = { _ in }) throws -> RecoveryPlan {
        let json = #"{"cause":"\#(cause)","state":"open","canRetry":\#(canRetry),"brain":{"kind":"acp","agentId":"goose"},"source":{"kind":"\#(source)","id":"goose","name":"Goose"}}"#
        var p = RecoveryPlan(recovery: try AcornJSON.decoder.decode(Recovery.self, from: Data(json.utf8)), message: message, hint: "Look at the log.", botName: "Pip", now: now)
        change(&p)
        return p
    }
    private func agent(_ more: String) throws -> AgentInfo { try AcornJSON.decoder.decode(AgentInfo.self, from: Data(#"{"id":"goose","name":"Goose",\#(more)}"#.utf8)) }
    private func provider(configured: Bool) throws -> ProviderInfo {
        try AcornJSON.decoder.decode(ProviderInfo.self, from: Data(#"{"id":"goose","name":"Goose","kind":"openai","configured":\#(configured)}"#.utf8))
    }

    @Test(arguments: [
        ("signed_out", "agent", [RecoveryPlan.Step.signIn, .brain, .goOn]), ("signed_out", "provider", [.key, .brain, .goOn]),
        ("key", "provider", [.key, .brain, .goOn]), ("not_installed", "agent", [.install, .brain]),
        ("model", "agent", [.brain, .goOn]), ("limit", "agent", [.brain, .goOn]),
        ("down", "agent", [.goOn, .brain]), ("a_new_cause", "agent", [.goOn, .brain]), ("interrupted", "agent", [.goOn]),
        ("spending", "agent", [.raise, .brain, .goOn]),
    ]) func whatHelpsComesFirst(cause: String, source: String, steps: [RecoveryPlan.Step]) throws {
        #expect(try plan(cause, source: source).steps == steps)
        #expect(try plan(cause, source: source, canRetry: false).steps == steps.filter { $0 != .goOn })
        // A device that may not set things up can only let the bot go on.
        #expect(try plan(cause, source: source) { $0.maySetUp = false }.steps == steps.filter { $0 == .goOn })
        // With another brain the cause no longer matters.
        #expect(try plan(cause, source: source) { $0.newBrain = "Claude Opus" }.steps == [.goOn, .brain])
    }

    @Test func aCauseThatIsGoneIsNotAskedForAgain() throws {
        let out = try plan("signed_out") { $0.agent = try? agent(#""auth":"required""#) }
        #expect(out.steps.first == .signIn && out.advice == "Sign in, then Pip can go on with this.")
        let back = try plan("signed_out") { $0.agent = try? agent(#""auth":"ok""#) }
        #expect(back.steps == [.goOn, .brain] && back.advice == "Goose is signed in again.")
        #expect(try plan("not_installed").advice == nil)
        let ready = try plan("not_installed") { $0.agent = try? agent(#""ready":true"#) }
        #expect(ready.steps == [.goOn, .brain] && ready.advice == "Goose is ready.")
    }

    @Test func theWordsFollowTheState() throws {
        #expect(try plan("down").title(.goOn) == "Try Again")
        #expect(try plan("interrupted").title(.goOn) == "Continue")
        let half = try plan("down") { $0.recovery.unclear = ["Send the mail"] }
        #expect(half.title(.goOn) == "Continue" && half.help(.goOn) == "Pip goes on where it stopped. What is done is not done again.")
        #expect(try plan("model").title(.brain) == "Choose Another Model…" && plan("down").title(.brain) == "Change Brain…")
        #expect(try plan("not_installed").title(.install) == "Install Goose")
        #expect(try plan("not_installed") { $0.agent = try? agent(#""installing":true"#) }.title(.install) == "Installing…")
        let noKey = try plan("key", source: "provider") { $0.provider = try? provider(configured: false) }
        #expect(noKey.title(.key) == "Add Key…" && noKey.advice == "Add a key, then Pip can go on with this.")
        let badKey = try plan("key", source: "provider") { $0.provider = try? provider(configured: true) }
        #expect(badKey.title(.key) == "Change Key…" && badKey.advice == "Check the key, then Pip can go on with this.")
        #expect(try plan("down") { $0.newBrain = "Claude Opus" }.advice == "Pip now runs on Claude Opus.")
        // The bot is gone.
        #expect(try plan("signed_out") { $0.botName = nil }.advice == "Sign in, then the bot can go on with this.")
    }

    @Test func aLimitIsWaitedForOnlyWhenItsEndIsKnown() throws {
        let open = try plan("limit")
        #expect(!open.canWaitForLimit && open.title(.goOn) == "Try Again")
        #expect(open.advice == "Goose does not say when it starts again. Try later, or change the brain.")
        #expect(try plan("limit", source: "provider").advice == "Look at the log.")
        let early = try plan("limit") { $0.recovery.resetsAt = now + 60 }
        #expect(early.canWaitForLimit && early.title(.goOn) == "Try Now" && early.advice == nil)
        #expect(try plan("limit") { $0.recovery.resetsAt = now - 60 }.title(.goOn) == "Try Again")
        #expect(try !plan("limit", canRetry: false) { $0.recovery.resetsAt = now + 60 }.canWaitForLimit)
        let other = try plan("limit") { $0.recovery.resetsAt = now + 60; $0.newBrain = "Claude Opus" }
        #expect(!other.canWaitForLimit && other.title(.goOn) == "Try Again")
    }

    @Test func aSpendingLimitOffersItsFallback() throws {
        let stopped = try plan("spending") { $0.recovery.spending = try? AcornJSON.decoder.decode(SpendingStop.self, from: Data(#"{"fallback":{"kind":"api","providerId":"openrouter","model":"x"}}"#.utf8)); $0.fallback = "OpenRouter X" }
        #expect(stopped.steps == [.raise, .fallback, .goOn] && stopped.title(.raise) == "Raise Limit…" && stopped.title(.fallback) == "Use OpenRouter X")
        #expect(stopped.advice == "Look at the log.")
        let raised = try plan("spending") { $0.maySpend = true }
        #expect(raised.steps == [.goOn, .brain] && raised.advice == "The limit is higher now.")
    }

    @Test func whatAProgramSaidGetsPlainWords() throws {
        #expect(try plan("key").headline == "It failed.")
        #expect(try plan("key", message: #"{"error":401}"#).headline == "Goose did not accept the key.")
        #expect(try plan("down", message: #"{"error":500}"#) { $0.recovery.source.name = "" }.headline == "The brain answered with an error.")
        // The note stands on the card by itself.
        #expect(try plan("down") { $0.recovery.note = "No fallback is set."; $0.hint = "No fallback is set. Try later." }.advice == "Try later.")
        #expect(try plan("down") { $0.recovery.note = "No fallback is set."; $0.hint = "No fallback is set." }.advice == nil)
    }

    @Test func theTimeStandsBehindUntil() throws {
        let store = Fixtures.store(), pip = Fixtures.bot("pip")
        for hours in [1.0, 24, 100] {
            let until = Date() + hours * 3600
            let words = StandInNote.words(FallbackNow(brain: .api("openrouter", model: "x"), cause: .limit, until: until), bot: pip, store: store)
            #expect(words.contains(" stands in \(LimitTime.until(until)): ") && !words.contains("until at ") && !words.contains("until on "), "\(words)")
        }
    }

    /// The settings of the turns could not be read, and the server refuses:
    /// the user hears the server's words, not that the server is too old.
    @Test func anActionOnTheSessionSaysTheRealError() async throws {
        struct Refuses: HTTPTransport {
            func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
                (Data(#"{"error":{"code":"internal","message":"The disk is full."}}"#.utf8), HTTPURLResponse(url: request.url!, statusCode: 500, httpVersion: nil, headerFields: nil)!)
            }
        }
        let store = AcornStore(account: Fixtures.account, transport: Refuses()), app = AppModel(store: store), pip = Fixtures.bot("pip")
        app.askSide(pip)
        #expect(app.panel == .side(pip.id))
        app.compactSession(pip)
        for _ in 0..<500 where store.lastError == nil { try await Task.sleep(for: .milliseconds(10)) }
        #expect(store.lastError?.message == "The disk is full." && app.notice == nil)
    }
}
