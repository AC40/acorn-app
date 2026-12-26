import Foundation
import Network
import Testing
@testable import AcornKit

@Suite("Files that go straight to the disk")
struct FileDownloadTests {
    /// A web server in this process: every request gets the same file.
    private final class FileServer: @unchecked Sendable {
        let url: URL
        private let listener: NWListener, asked: AsyncStream<String>

        init(_ body: String) async throws {
            let listener = try NWListener(using: .tcp, on: .any)
            self.listener = listener
            let (asked, ask) = AsyncStream<String>.makeStream()
            listener.newConnectionHandler = { c in
                c.start(queue: .global())
                c.receive(minimumIncompleteLength: 1, maximumLength: 65536) { data, _, _, _ in
                    ask.yield(String(decoding: data ?? Data(), as: UTF8.self))
                    let answer = "HTTP/1.1 200 OK\r\nContent-Type: application/zip\r\nContent-Length: \(body.utf8.count)\r\nConnection: close\r\n\r\n\(body)"
                    c.send(content: Data(answer.utf8), isComplete: true, completion: .idempotent)
                }
            }
            let port = await withCheckedContinuation { cont in
                listener.stateUpdateHandler = { [listener] in if case .ready = $0 { cont.resume(returning: listener.port!.rawValue) } }
                listener.start(queue: .global())
            }
            url = URL(string: "http://127.0.0.1:\(port)")!
            self.asked = asked
        }

        /// The first line and the headers of the next request.
        func next() async -> String { await asked.first { _ in true } ?? "" }
        deinit { listener.cancel() }
    }

    /// The device was paired in the home network, and is somewhere else now.
    @Test(.timeLimit(.minutes(1))) func aZipComesFromTheAddressThatAnswers() async throws {
        let server = try await FileServer("zip")
        let home = URL(string: "http://127.0.0.1:1")!
        var account = ServerAccount(serverURL: home, token: "acd_test", deviceId: "dev", serverName: "Oak")
        account.addresses = ServerAddresses(told: [server.url], proves: true)
        let api = APIClient(account: account, transport: ServerRouteTests.Net([server.url: .mine]))
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString), file = folder.appendingPathComponent("a.zip")
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: folder) }

        try Data("an older one".utf8).write(to: file)
        try await api.downloadZip(root: .shared, paths: ["/a b"], to: file)
        #expect(try String(contentsOf: file, encoding: .utf8) == "zip")
        #expect(await server.next().hasPrefix("GET /api/files/zip?root=shared&path=/a%20b "))

        try await api.exportChatZip(thread: "t1", ChatExportOptions(), to: file)
        #expect(await server.next().hasPrefix("GET /api/threads/t1/export?files=true "))

        let sound = try await api.downloadMeetingAudio("m1", name: "Talk", contentType: "audio/mpeg")
        #expect(sound.lastPathComponent == "Talk.m4a")
    }
}
