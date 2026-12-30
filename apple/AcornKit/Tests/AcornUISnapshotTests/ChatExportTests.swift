import AcornFixtures
import AcornKit
import Foundation
import PDFKit
import Testing
@testable import AcornUI

private nonisolated final class Zipper: URLProtocol {
    static let host = "export.example"
    override class func canInit(with request: URLRequest) -> Bool { request.url?.host() == host }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    override func stopLoading() {}
    override func startLoading() {
        var sent = Data("\(request.httpMethod ?? "") \(request.url?.query() ?? "")\n".utf8)
        if let body = request.httpBodyStream ?? request.httpBody.map(InputStream.init(data:)) {
            body.open()
            defer { body.close() }
            var part = [UInt8](repeating: 0, count: 65_536)
            while case let n = body.read(&part, maxLength: part.count), n > 0 { sent.append(contentsOf: part[..<n]) }
        }
        client?.urlProtocol(self, didReceive: HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: sent)
        client?.urlProtocolDidFinishLoading(self)
    }
}

private nonisolated final class FolderOfOneTest: Sendable {
    let url = FileManager.default.temporaryDirectory.appendingPathComponent("acorn-chat-export-\(UUID().uuidString)")
    deinit { try? FileManager.default.removeItem(at: url) }
}

@Suite("Making the file of a chat")
struct ChatExportTests {
    private let folder: FolderOfOneTest
    private let export: ChatExport

    init() {
        folder = FolderOfOneTest()
        export = ChatExport(folder: folder.url)
    }

    private func file(_ format: ChatExport.Format, withFiles: Bool = false, _ answer: ScriptedTransport.Answer = .json(200, "# Chat with Pip\n\n**You** · 15:04\n\nHello Pip.")) async -> URL? {
        let api = APIClient(baseURL: URL(string: "http://\(Zipper.host)")!, transport: ScriptedTransport(answers: ["GET /api/threads/t/export": answer]))
        return await export.file(of: "t", named: "Chat with Pip", as: format, ChatExportOptions(), withFiles: withFiles, api: api)
    }

    @Test func markdownIsWhatTheServerWrote() async throws {
        let file = try #require(await file(.markdown)), text = try String(contentsOf: file, encoding: .utf8)
        #expect(file.lastPathComponent == "Chat with Pip.md" && text.hasSuffix("Hello Pip."))
        #expect(export.state == .done && !export.isRunning)
    }

    @Test func aPDFIsDrawnFromIt() async throws {
        let file = try #require(await file(.pdf))
        #expect(file.path.hasPrefix(folder.url.path + "/"))
        #expect(file.lastPathComponent == "Chat with Pip.pdf" && PDFDocument(url: file)?.string?.contains("Hello Pip.") == true)
    }

    @Test func withAttachmentsTheServerPacksThePDF() async throws {
        URLProtocol.registerClass(Zipper.self)
        defer { URLProtocol.unregisterClass(Zipper.self) }
        let pdf = try #require(await file(.pdf, withFiles: true)), sent = try Data(contentsOf: pdf)
        #expect(pdf.lastPathComponent == "Chat with Pip.zip" && sent.starts(with: Data("POST \n%PDF".utf8)))
        let markdown = try #require(await file(.markdown, withFiles: true))
        #expect(try Data(contentsOf: markdown) == Data("GET files=true\n".utf8))
    }

    @Test func aFaultIsShownAndTheNextTryStartsAnew() async {
        #expect(await file(.pdf, .json(500, #"{"error":{"code":"internal","message":"The server is tired."}}"#)) == nil)
        guard case .failed(let error) = export.state else { Issue.record("\(export.state)"); return }
        #expect(error.message == "The server is tired." && !export.isRunning)
        #expect(await file(.markdown) != nil && export.state == .done)
    }

    @Test func aCancelledExportIsNoFault() async throws {
        let work = Task { await file(.markdown, .silence) }
        try await until("the server is asked") { export.state == .reading }
        work.cancel()
        #expect(await work.value == nil && export.state == .idle)
    }
}
