import AcornKit
import Foundation
import Observation

@Observable
final class ChatExport {
    enum Format: String, CaseIterable { case markdown = "Markdown", pdf = "PDF" }

    enum State: Equatable {
        case idle
        case reading
        case drawing(Double)
        case done
        case failed(AcornError)
    }

    private(set) var state = State.idle
    private let folder: URL

    init(folder: URL = FilePreviewLoader.folder) { self.folder = folder }

    var isRunning: Bool {
        switch state {
        case .reading, .drawing: true
        case .idle, .done, .failed: false
        }
    }

    func file(of thread: String, named name: String, as format: Format, _ options: ChatExportOptions, withFiles: Bool, api: APIClient) async -> URL? {
        state = .reading
        do {
            let file = try await make(thread, name, format, options, withFiles, api)
            try Task.checkCancellation()
            state = .done
            return file
        } catch {
            state = Task.isCancelled ? .idle : .failed(AcornError.from(error))
            return nil
        }
    }

    private func make(_ thread: String, _ name: String, _ format: Format, _ options: ChatExportOptions, _ withFiles: Bool, _ api: APIClient) async throws -> URL {
        var pdf: URL?
        if format == .pdf {
            let text = try await api.exportChat(thread: thread, options)
            let file = FilePreviewLoader.urlDeletedAtNextLaunch(name: name + ".pdf", in: folder)
            try await ChatPDF.write(String(decoding: text, as: UTF8.self), to: file) { state = .drawing($0) }
            state = .reading
            pdf = file
        }
        if withFiles {
            let zip = FilePreviewLoader.urlDeletedAtNextLaunch(name: name + ".zip", in: folder)
            try await api.exportChatZip(thread: thread, options, pdf: pdf, to: zip)
            return zip
        }
        if let pdf { return pdf }
        return try FileExport.temporaryFile(try await api.exportChat(thread: thread, options), name: name + ".md", in: folder)
    }
}
