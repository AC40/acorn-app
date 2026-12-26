import SwiftUI
#if canImport(UIKit)
import UIKit
#elseif canImport(AppKit)
import AppKit
#endif

/// Saving and sharing files the server holds.
@MainActor
enum FileExport {
    /// Writes data to a temporary file with this name (for Quick Look, the
    /// share sheet and drags).
    static func temporaryFile(_ data: Data, name: String) throws -> URL {
        let url = FilePreviewLoader.tempURL(name: name)
        try data.write(to: url)
        return url
    }

    /// Mac: asks where to save, then puts the file there. iPhone: the
    /// share sheet (which has "Save to Files").
    static func saveOrShare(_ file: URL) async throws {
        #if os(macOS)
        let panel = NSSavePanel()
        panel.nameFieldStringValue = file.lastPathComponent
        panel.canCreateDirectories = true
        guard await panel.begin() == .OK, let place = panel.url else { return }
        try await put(file, at: place)
        #else
        share([file])
        #endif
    }

    /// Puts a copy of the file at `target`. What was there stays until the
    /// new file is whole: the disk may be full, or taken out.
    @concurrent nonisolated static func put(_ file: URL, at target: URL) async throws {
        let files = FileManager.default
        let beside = try files.url(for: .itemReplacementDirectory, in: .userDomainMask, appropriateFor: target, create: true)
        defer { try? files.removeItem(at: beside) }
        let copy = beside.appendingPathComponent(target.lastPathComponent)
        try files.copyItem(at: file, to: copy)
        // Its own permissions: a file with secrets must not take over looser ones.
        _ = try files.replaceItemAt(target, withItemAt: copy, options: .usingNewMetadataOnly)
    }

    #if os(iOS)
    /// The system share sheet over the top view controller. `onDone`: the
    /// files are no longer needed.
    static func share(_ items: [Any], onDone: @escaping () -> Void = {}) {
        guard let scene = UIApplication.shared.connectedScenes.compactMap({ $0 as? UIWindowScene }).first(where: { $0.activationState == .foregroundActive })
                ?? UIApplication.shared.connectedScenes.compactMap({ $0 as? UIWindowScene }).first,
              var top = scene.keyWindow?.rootViewController else { return onDone() }
        while let next = top.presentedViewController { top = next }
        let vc = UIActivityViewController(activityItems: items, applicationActivities: nil)
        // After a cancelled activity the sheet is still there for another one.
        vc.completionWithItemsHandler = { activity, completed, _, _ in if completed || activity == nil { onDone() } }
        vc.popoverPresentationController?.sourceView = top.view
        vc.popoverPresentationController?.sourceRect = CGRect(x: top.view.bounds.midX, y: top.view.bounds.maxY - 80, width: 1, height: 1)
        top.present(vc, animated: true)
    }
    #endif
}

/// A picture from the server (needs the device token), kept in memory for
/// the session so that scrolling back does not load it again.
struct RemoteImage: View {
    var url: String
    var api: APIClient
    /// The longer side, in pixels: what is shown needs no more.
    var maxPixel: CGFloat = 1200
    @State private var picture: Pictures.Picture?
    @State private var failed = false

    var body: some View {
        let shown = picture ?? Pictures.cached(url, maxPixel: maxPixel, api: api)
        Group {
            if let shown {
                shown.image.resizable().aspectRatio(shown.aspect, contentMode: .fit)
            } else {
                Rectangle().fill(AcornColor.sunken)
                    .aspectRatio(Pictures.aspect(url) ?? 4 / 3, contentMode: .fit)
                    .overlay {
                        if failed {
                            Image(systemName: "photo").foregroundStyle(AcornColor.inkTertiary)
                        } else {
                            ProgressView().controlSize(.small)
                        }
                    }
            }
        }
        .task(id: url) {
            failed = false
            picture = await Pictures.load(url, maxPixel: maxPixel, api: api)
            failed = picture == nil && !Task.isCancelled
        }
    }
}
