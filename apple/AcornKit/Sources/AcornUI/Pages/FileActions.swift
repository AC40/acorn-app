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

    /// Mac: asks where to save, then copies the file there. iPhone: the
    /// share sheet (which has "Save to Files").
    static func saveOrShare(_ file: URL) {
        #if os(macOS)
        let panel = NSSavePanel()
        panel.nameFieldStringValue = file.lastPathComponent
        panel.canCreateDirectories = true
        panel.begin { response in
            guard response == .OK, let dest = panel.url else { return }
            try? FileManager.default.removeItem(at: dest)
            try? FileManager.default.copyItem(at: file, to: dest)
        }
        #else
        share([file])
        #endif
    }

    #if os(iOS)
    /// The system share sheet over the top view controller.
    static func share(_ items: [Any]) {
        guard let scene = UIApplication.shared.connectedScenes.compactMap({ $0 as? UIWindowScene }).first(where: { $0.activationState == .foregroundActive })
                ?? UIApplication.shared.connectedScenes.compactMap({ $0 as? UIWindowScene }).first,
              var top = scene.keyWindow?.rootViewController else { return }
        while let next = top.presentedViewController { top = next }
        let vc = UIActivityViewController(activityItems: items, applicationActivities: nil)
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
