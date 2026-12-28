import Foundation
import Testing

@Suite("Intents in the source", .readsTheSource)
struct IntentSourceTests {
    private func intents(in folder: String) throws -> [(name: String, text: String)] {
        try SourceFiles.swift(in: folder).flatMap { file in
            ("\n" + file.text).components(separatedBy: "\nstruct ").dropFirst().compactMap { text in
                text.firstMatch(of: /^(\w+): AppIntent \{/).map { (name: String($0.1), text: text) }
            }
        }
    }

    @Test func whatAsksSendsOrRunsUnlocksFirst() throws {
        let intents = try intents(in: "Apps/Shared/AppIntents")
        #expect(intents.count >= 3)
        for i in intents {
            #expect(i.text.contains(/func perform\(\)[^\n]*\{\n\s*try await unlockFirst\(\)\n/), "\(i.name) works past the app lock")
        }
    }

    @Test func shortcutsCannotAnswerARequestThatNobodyHasRead() throws {
        let answer = try #require(intents(in: "Apps/Shared/Intents").first { $0.name == "AnswerRequestIntent" })
        #expect(answer.text.contains("static let isDiscoverable = false"))
    }
}
