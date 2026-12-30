import SwiftUI
#if canImport(UIKit)
import UIKit
#elseif canImport(AppKit)
import AppKit
#endif

@MainActor
enum FileExport {
    static func temporaryFile(_ data: Data, name: String, in folder: URL = FilePreviewLoader.folder) throws -> URL {
        let url = FilePreviewLoader.urlDeletedAtNextLaunch(name: name, in: folder)
        try data.write(to: url)
        return url
    }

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

    @concurrent nonisolated static func put(_ file: URL, at target: URL) async throws {
        let files = FileManager.default
        let beside = try files.url(for: .itemReplacementDirectory, in: .userDomainMask, appropriateFor: target, create: true)
        defer { try? files.removeItem(at: beside) }
        let copy = beside.appendingPathComponent(target.lastPathComponent)
        try files.copyItem(at: file, to: copy)
        _ = try files.replaceItemAt(target, withItemAt: copy, options: .usingNewMetadataOnly)
    }

    #if os(iOS)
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

struct RemoteImage: View {
    var url: String
    var api: APIClient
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
        .loads(id: url) {
            failed = false
            picture = await Pictures.load(url, maxPixel: maxPixel, api: api)
            failed = picture == nil && !Task.isCancelled
        }
    }
}
