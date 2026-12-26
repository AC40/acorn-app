import AcornKit
import Foundation
import Observation

/// Makes the file of a chat: reads it from the server, draws the PDF, and
/// packs it with its attachments. Cancelling the task that asks ends all of it.
@Observable
final class ChatExport {
    enum Format: String, CaseIterable { case markdown = "Markdown", pdf = "PDF" }

    enum State: Equatable {
        case idle
        /// The server works.
        case reading
        /// How far the PDF is, 0 to 1.
        case drawing(Double)
        case done
        case failed(AcornError)
    }

    private(set) var state = State.idle

    var isRunning: Bool {
        switch state {
        case .reading, .drawing: true
        case .idle, .done, .failed: false
        }
    }

    /// Nil when it was cancelled or failed; `state` says which.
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
            let file = FilePreviewLoader.tempURL(name: name + ".pdf")
            try await ChatPDF.write(String(decoding: text, as: UTF8.self), to: file) { state = .drawing($0) }
            state = .reading
            pdf = file
        }
        if withFiles {
            let zip = FilePreviewLoader.tempURL(name: name + ".zip")
            try await api.exportChatZip(thread: thread, options, pdf: pdf, to: zip)
            return zip
        }
        if let pdf { return pdf }
        return try FileExport.temporaryFile(try await api.exportChat(thread: thread, options), name: name + ".md")
    }
}
