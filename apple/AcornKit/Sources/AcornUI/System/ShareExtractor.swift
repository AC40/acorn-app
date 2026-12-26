import AcornKit
import Foundation
import UniformTypeIdentifiers

/// Takes what another app shares: text, links, pictures, films and files.
/// Files are copied to the item's folder at once, one after another, so that
/// a large one never has to fit in memory.
public struct ShareExtractor {
    let stage: ShareOutbox.Stage

    public init(stage: ShareOutbox.Stage) { self.stage = stage }

    public func read(_ items: [NSExtensionItem]) async -> ShareContent {
        var out = ShareContent()
        for item in items {
            let title = item.attributedTitle?.string ?? ""
            let words = item.attributedContentText?.string.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            let before = out
            for p in item.attachments ?? [] { await take(p, title: title.isEmpty ? words : title, into: &out) }
            let gotLink = out.links.count > before.links.count, gotText = out.texts.count > before.texts.count
            // Safari gives a page's name as the text next to its link, and it is then the link's title.
            if !words.isEmpty, !gotText, !(gotLink && words.count < 300 && !words.contains("\n")) { addText(words, to: &out) }
        }
        return out
    }

    /// One attachment, in the most useful form it has.
    private func take(_ p: NSItemProvider, title: String, into out: inout ShareContent) async {
        let types = p.registeredTypeIdentifiers.compactMap { UTType($0) }
        func has(_ t: UTType) -> Bool { types.contains { $0.conforms(to: t) } }

        // A file, a picture or a film before its address: a photo also has a
        // file URL that only the other app can open.
        let isWeb = has(.url) && !has(.fileURL)
        if isWeb, let url = await url(p), !url.isFileURL {
            return out.links.append(.init(url: url, title: title.isEmpty || title == url.absoluteString ? nil : title))
        }
        if let type = types.first(where: { Self.isFile($0) }) {
            // Without a suggested name the system's copy is called "PDF document.pdf".
            var name = p.suggestedName
            if name?.isEmpty != false, let url = await url(p), url.isFileURL { name = url.lastPathComponent }
            do { return out.files.append(try await file(p, type: type, name: name)) } catch { return note(error, name: name, &out) }
        }
        if has(.fileURL), let url = await url(p), url.isFileURL {
            do { return out.files.append(try copy(url, name: nil)) } catch { return note(error, name: url.lastPathComponent, &out) }
        }
        if has(.plainText) || has(.text), let text = await text(p) {
            if let url = Self.onlyLink(text) { return out.links.append(.init(url: url)) }
            return addText(text, to: &out)
        }
        if let type = types.first(where: { $0.conforms(to: .data) }) {
            do { return out.files.append(try await file(p, type: type, name: p.suggestedName)) } catch { return note(error, name: p.suggestedName, &out) }
        }
        out.problems.append(String(localized: "Acorn can't take “\(p.suggestedName ?? String(localized: "this item"))”."))
    }

    /// Things that are files for the user. Text and links are not.
    static func isFile(_ t: UTType) -> Bool {
        guard t.conforms(to: .data) || t.conforms(to: .package) else { return false }
        if t.conforms(to: .url) || t == .plainText || t == .utf8PlainText || t == .text || t == .rtf || t.identifier.hasPrefix("com.apple.webarchive") || t == .html { return false }
        return !t.identifier.hasPrefix("com.apple.uikit") && t != .propertyList && t != .data
    }

    static func onlyLink(_ text: String) -> URL? {
        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !t.contains(where: \.isWhitespace), t.hasPrefix("https://") || t.hasPrefix("http://"), let url = URL(string: t), url.host != nil else { return nil }
        return url
    }

    private func addText(_ text: String, to out: inout ShareContent) {
        guard !out.texts.contains(text) else { return }
        guard text.utf8.count > ShareContent.longText else { return out.texts.append(text) }
        // A whole book in the message field helps nobody.
        do { out.files.append(try stage.add(Data(text.utf8), name: String(localized: "Shared text.txt"), mimeType: "text/plain")) } catch { note(error, name: String(localized: "Shared text"), &out) }
    }

    private func note(_ error: any Error, name: String?, _ out: inout ShareContent) {
        let e = AcornError.from(error)
        out.problems.append(e.code.hasPrefix("share_") || e.code == "disk" ? [e.message, e.hint].compactMap { $0 }.joined(separator: " ") : String(localized: "“\(name ?? String(localized: "A file"))” could not be read."))
    }

    // MARK: Item providers

    private func url(_ p: NSItemProvider) async -> URL? {
        await withCheckedContinuation { cont in
            _ = p.loadObject(ofClass: URL.self) { url, _ in cont.resume(returning: url) }
        }
    }

    private func text(_ p: NSItemProvider) async -> String? {
        await withCheckedContinuation { cont in
            _ = p.loadObject(ofClass: String.self) { s, _ in cont.resume(returning: s) }
        }
    }

    private func file(_ p: NSItemProvider, type: UTType, name suggested: String?) async throws -> ShareFile {
        let stage = stage
        return try await withCheckedThrowingContinuation { cont in
            // The file at `url` is gone when the closure ends: copy it inside.
            p.loadFileRepresentation(forTypeIdentifier: type.identifier) { url, error in
                cont.resume(with: Result {
                    guard let url else { throw error ?? CocoaError(.fileReadUnknown) }
                    return try Self.copy(url, name: Self.name(suggested, file: url, type: type), mimeType: type.preferredMIMEType, to: stage)
                })
            }
        }
    }

    private func copy(_ url: URL, name: String?) throws -> ShareFile { try Self.copy(url, name: name, mimeType: nil, to: stage) }

    nonisolated static func copy(_ url: URL, name: String?, mimeType: String?, to stage: ShareOutbox.Stage) throws -> ShareFile {
        let open = url.startAccessingSecurityScopedResource()
        defer { if open { url.stopAccessingSecurityScopedResource() } }
        return try stage.add(copying: url, name: name, mimeType: mimeType)
    }

    /// The name the other app gives, with the ending of the file.
    nonisolated static func name(_ suggested: String?, file: URL, type: UTType) -> String {
        let ending = file.pathExtension.isEmpty ? type.preferredFilenameExtension ?? "" : file.pathExtension
        guard let s = suggested?.trimmingCharacters(in: .whitespaces), !s.isEmpty else {
            return file.pathExtension.isEmpty && !ending.isEmpty ? file.lastPathComponent + "." + ending : file.lastPathComponent
        }
        if ending.isEmpty || (s as NSString).pathExtension.lowercased() == ending.lowercased() { return s }
        return s + "." + ending
    }
}
