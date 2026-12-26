import Foundation
import Testing
@testable import AcornKit

private let env = ProcessInfo.processInfo.environment

/// The share sheet, Siri and the widgets against a real server and a real bot:
/// `ACORN_LIVE_URL` and `ACORN_LIVE_TOKEN_FILE` of `tools/testserver.sh`.
@Suite("System features, live", .serialized, .enabled(if: env["ACORN_LIVE_URL"] != nil))
struct SystemLiveTests {
    let account: ServerAccount
    let space = SharedSpace(root: FileManager.default.temporaryDirectory.appendingPathComponent("acorn-live-\(UUID().uuidString)"))
    var service: BotService { BotService(account: account, transport: URLSessionTransport()) }

    init() throws {
        let token = try String(contentsOfFile: env["ACORN_LIVE_TOKEN_FILE"] ?? "", encoding: .utf8).trimmingCharacters(in: .whitespacesAndNewlines)
        account = ServerAccount(serverURL: URL(string: env["ACORN_LIVE_URL"]!)!, token: token, deviceId: "live", serverName: "live")
    }

    private func bot() async throws -> GlanceChat { try #require(try await GlanceLoader.fetch(account, transport: URLSessionTransport()).chats.first { !$0.isGroup }) }

    @Test func aSharedFileReachesTheBotAndIsRead() async throws {
        let chat = try await bot(), box = ShareOutbox(space: space), stage = try box.stage()
        let word = "walnut\(Int.random(in: 1000...9999))"
        let small = try stage.add(Data("The secret word is \(word).".utf8), name: "Word.txt", mimeType: "text/plain")
        // 60 MB of zeros, as large as a film.
        let big = FileManager.default.temporaryDirectory.appendingPathComponent("Film \(UUID().uuidString.prefix(4)).bin")
        FileManager.default.createFile(atPath: big.path, contents: nil)
        let h = try FileHandle(forWritingTo: big)
        try h.truncate(atOffset: 60 << 20)
        try h.close()
        let film = try stage.add(copying: big)
        try FileManager.default.removeItem(at: big)
        let item = ShareItem(id: stage.id, accountId: account.id, chat: chat, text: "Read Word.txt and answer with the secret word only. Ignore the other file.", files: [small, film])
        try box.save(item, from: stage)
        let sender = ShareSender(space: space, credentials: InMemoryCredentialStore([account]), transport: URLSessionTransport(), files: URLSessionFileTransport())
        guard case .sent(let id) = await sender.send(item.id) else { Issue.record("not sent"); return }
        #expect(box.items().isEmpty)
        let api = APIClient(baseURL: account.serverURL, token: account.token, transport: URLSessionTransport())
        for _ in 0..<60 {
            if let r = BotService.reply(in: try await api.items(thread: try #require(chat.threadId)).items, to: try #require(id)) {
                guard case .answer(let text, _) = r else { Issue.record("\(r)"); return }
                #expect(text.lowercased().contains(word))
                return
            }
            try await Task.sleep(for: .seconds(2))
        }
        Issue.record("no answer")
    }

    @Test func askGivesTheAnswer() async throws {
        let r = try await service.ask("What is 6 times 7? Answer with the number only.", chat: try await bot(), waiting: .seconds(60))
        guard case .answer(let text, _) = r else { Issue.record("\(r)"); return }
        #expect(text.contains("42"))
    }

    @Test func theWidgetsGetTheRealThing() async throws {
        guard case .ready(let g, true) = await GlanceLoader(space: space, credentials: InMemoryCredentialStore([account]), transport: URLSessionTransport.brief).load() else { Issue.record("not loaded"); return }
        #expect(g.chats.count >= 2)
        let wrong = ServerAccount(serverURL: account.serverURL, token: "wrong", deviceId: "x", serverName: "x")
        #expect(await GlanceLoader(space: space, credentials: InMemoryCredentialStore([wrong]), transport: URLSessionTransport.brief).load() == .refused)
    }
}
