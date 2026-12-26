import AcornFixtures
import Foundation
import Testing
@testable import AcornKit
@testable import AcornUI

@Suite("Steps of the import of memories")
struct MemoryImportStepTests {
    private typealias Sheet = MemoryImportSheet

    private func list() throws -> MemoryImportList {
        try AcornJSON.decoder.decode(MemoryImportList.self, from: Data(#"{"items":[{"text":"Likes tea","kind":"fact"},{"text":"Has a dog","kind":"fact"}],"prose":false,"leftOut":0}"#.utf8))
    }

    @Test func backAndForthKeepsWhatTheUserChanged() throws {
        let source = Sheet.Source(text: "- Likes tea", forAll: false)
        var step = Sheet.Step.check(Sheet.Checklist(try list(), from: source))
        step.drafts[0].on = false
        step.drafts[1].item.text = "Has two dogs"
        let changed = step.checklist?.drafts
        step.goBack()
        #expect(step.checklist == nil)
        // The rows that fade out still ask for theirs.
        #expect(step.drafts == changed)
        let returned = step.returns(to: source)
        #expect(returned && step.checklist?.drafts == changed)
    }

    @Test func anotherAnswerOrOtherBotsAreReadAnew() throws {
        var step = Sheet.Step.check(Sheet.Checklist(try list(), from: .init(text: "a", forAll: false)))
        step.goBack()
        for other in [Sheet.Source(text: "b", forAll: false), .init(text: "a", forAll: true)] {
            let returned = step.returns(to: other)
            #expect(!returned && step.checklist == nil)
        }
        var fresh = Sheet.Step.paste(left: nil)
        let returned = fresh.returns(to: .init(text: "a", forAll: false))
        #expect(!returned)
    }
}

@MainActor
@Suite("Opening a bot file")
struct BotFileOpeningTests {
    /// Answers when it is told to, and notes what it was asked.
    private actor Server: HTTPTransport {
        private(set) var calls: [String] = []
        private var waiting: CheckedContinuation<Void, Never>?
        private var isOpen = false

        func send(_ r: URLRequest) async throws -> (Data, HTTPURLResponse) {
            calls.append("\(r.httpMethod ?? "GET") \(r.url!.path)")
            if r.httpMethod == "POST", !isOpen { await withCheckedContinuation { waiting = $0 } }
            return try await FixtureTransport().send(r)
        }

        func answer() {
            isOpen = true
            waiting?.resume()
            waiting = nil
        }
    }

    @Test func aSheetClosedMeanwhileLeavesNothingOnTheServer() async throws {
        let server = Server(), api = APIClient(baseURL: Fixtures.account.serverURL, transport: server)
        let opening = Task { try await ImportBotSheet.offer(in: Data(), api: api) }
        try await until("the file is on its way") { await server.calls.count == 1 }
        opening.cancel()
        await server.answer()
        #expect(try await opening.value == nil)
        let calls = await server.calls
        #expect(calls.count == 2 && calls.last?.hasPrefix("DELETE ") == true, "\(calls)")
    }

    @Test func anOpenSheetGetsTheBot() async throws {
        let server = Server(), api = APIClient(baseURL: Fixtures.account.serverURL, transport: server)
        await server.answer()
        #expect(try await ImportBotSheet.offer(in: Data(), api: api) != nil)
        #expect(await server.calls.count == 1)
    }

    /// Only the copy that the system left is Acorn's to delete.
    @Test func aFolderOfTheUserWithTheSameNameIsNotAcorns() throws {
        let documents = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        let own = documents.appending(path: "Inbox"), users = documents.appending(path: "Work/Inbox")
        for folder in [own, users] { try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true) }
        defer { try? FileManager.default.removeItem(at: documents) }
        #expect(ImportBotSheet.isCopyForAcorn(own.appending(path: "ada.acornbot"), documents: documents))
        #expect(!ImportBotSheet.isCopyForAcorn(users.appending(path: "ada.acornbot"), documents: documents))
        #expect(!ImportBotSheet.isCopyForAcorn(documents.appending(path: "ada.acornbot"), documents: documents))
    }
}
