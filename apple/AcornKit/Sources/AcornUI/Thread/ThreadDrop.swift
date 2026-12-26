import SwiftUI
import UniformTypeIdentifiers

/// Files dropped anywhere on a thread go into its message.
struct ThreadDrop: ViewModifier {
    var draft: DraftContext
    var name: String
    /// Over the thread; the message field reports for itself (`dropOnField`).
    @State private var over = false

    func body(content: Content) -> some View {
        content
            .overlay {
                if over || draft.dropOnField { DropHint(name: name).transition(.opacity.animation(Motion.fade)) }
            }
            .onDrop(of: Self.types, isTargeted: $over) { providers in
                draft.dropped += providers
                return !providers.isEmpty
            }
    }

    #if os(macOS)
    static let types: [UTType] = [.fileURL, .image]
    #else
    static let types: [UTType] = [.item]
    #endif
}

/// What the whole thread shows while files are held over it.
struct DropHint: View {
    var name: String

    var body: some View {
        ZStack {
            Rectangle().fill(AcornColor.canvas.opacity(0.95))
            VStack(spacing: 10) {
                Image(systemName: "arrow.down.doc.fill").font(.system(size: 30, weight: .medium)).foregroundStyle(AcornColor.accent)
                Text("Drop to attach").font(.acornTitle).foregroundStyle(AcornColor.ink)
                Text("The files go into your message to \(name). Nothing is sent yet.")
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.center)
            }
            .padding(24)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .acornSurface(AcornColor.accentSoft, radius: Radius.panel, stroke: AcornColor.accent, lineWidth: 2, dash: [8, 6])
            .padding(14)
        }
        .allowsHitTesting(false)
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("drop-hint")
    }
}

extension DraftFiles {
    /// Reads what was dropped: a file from its place, a picture (from a web
    /// page or Photos) from its data.
    func add(dropped: [NSItemProvider], store: AcornStore) {
        // One after the other: the files keep the order they were dropped in.
        Task {
            for p in dropped { await add(p, store: store) }
        }
    }

    private func add(_ p: NSItemProvider, store: AcornStore) async {
        if p.hasItemConformingToTypeIdentifier(UTType.fileURL.identifier) {
            guard let data = try? await p.data(for: .fileURL), let url = URL(dataRepresentation: data, relativeTo: nil) else {
                return onError(AcornError(code: "drop", message: String(localized: "Couldn't read what was dropped."), hint: String(localized: "Attach the file with the + button instead.")))
            }
            return add([url], store: store)
        }
        guard let type = p.registeredContentTypes.first(where: { $0.conforms(to: .image) }) ?? p.registeredContentTypes.first(where: { $0.conforms(to: .data) }) else { return }
        add(store: store) {
            let data = try await p.data(for: type)
            let ext = type.preferredFilenameExtension ?? "dat"
            let base = p.suggestedName ?? String(localized: "Picture")
            return ((base as NSString).pathExtension.isEmpty ? "\(base).\(ext)" : base, type.preferredMIMEType ?? "application/octet-stream", data)
        }
    }
}

extension NSItemProvider {
    fileprivate func data(for type: UTType) async throws -> Data {
        try await withCheckedThrowingContinuation { c in
            _ = loadDataRepresentation(for: type) { data, error in
                if let data { c.resume(returning: data) } else { c.resume(throwing: error ?? CocoaError(.fileReadUnknown)) }
            }
        }
    }
}
