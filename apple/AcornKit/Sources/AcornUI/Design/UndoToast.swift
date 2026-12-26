import SwiftUI

/// What was just done and how to take it back.
public struct UndoOffer: Identifiable, Equatable {
    public let id = UUID()
    public var text: String
    var symbol = "trash"
    /// Which place shows it (a sheet, the settings window); nil: the main window.
    var host: UUID?
    /// Nil: only a message (the undo failed).
    var run: (@MainActor () async throws -> Void)?

    public static func == (a: UndoOffer, b: UndoOffer) -> Bool { a.id == b.id }
}

extension EnvironmentValues {
    /// The nearest place that shows undo toasts; pass it to `AppModel.delete`.
    @Entry var undoHost: UUID?
}

extension View {
    /// Shows undo toasts at the bottom of this view. The main window is the
    /// root: it also shows an offer whose own place is gone (a sheet that closed).
    func undoToasts(isRoot: Bool = false, bottom: CGFloat = 20) -> some View {
        modifier(UndoToasts(isRoot: isRoot, bottom: bottom))
    }
}

private struct UndoToasts: ViewModifier {
    var isRoot: Bool
    var bottom: CGFloat
    @State private var id = UUID()
    @Environment(AppModel.self) private var app

    func body(content: Content) -> some View {
        content
            .environment(\.undoHost, id)
            .overlay(alignment: .bottom) { UndoSlot(host: id, isRoot: isRoot).padding(.bottom, bottom) }
            .onAppear { app.root.undoHosts.insert(id) }
            .onDisappear { app.root.undoHosts.remove(id) }
    }
}

/// The place of the toast. It watches the offer itself, so that the window or
/// sheet around it is not built again.
private struct UndoSlot: View {
    var host: UUID
    var isRoot: Bool
    @Environment(AppModel.self) private var app

    var body: some View {
        let offer = app.root.undo.flatMap { shows($0) ? $0 : nil }
        ZStack {
            if let offer { UndoToast(offer: offer).id(offer.id).transition(Motion.reduced ? .opacity : .riseFromBelow) }
        }
        .animation(Motion.enter, value: offer?.id)
    }

    private func shows(_ offer: UndoOffer) -> Bool {
        if offer.host == host { return true }
        return isRoot && (offer.host.map { !app.root.undoHosts.contains($0) } ?? true)
    }
}

/// "Deleted Ada · Undo". Goes away by itself, but not under the pointer.
struct UndoToast: View {
    var offer: UndoOffer
    @Environment(AppModel.self) private var app
    @Environment(\.accessibilityVoiceOverEnabled) private var voiceOver
    @State private var hovers = false

    var body: some View {
        HStack(spacing: Space.s) {
            Image(systemName: offer.symbol).font(.system(size: 12, weight: .semibold)).foregroundStyle(offer.run == nil ? AcornColor.rust : AcornColor.inkSecondary)
            Text(offer.text).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(2)
                .fixedSize(horizontal: false, vertical: true)
            if offer.run != nil {
                Button { app.runUndo() } label: {
                    Text("Undo").font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.accent)
                        .padding(.horizontal, 6).padding(.vertical, 4).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                #if os(macOS)
                .help("Undo (⌘Z)")
                #endif
                .accessibilityIdentifier("undo")
            }
            Button { app.root.undo = nil } label: {
                Image(systemName: "xmark").font(.system(size: 10, weight: .bold)).frame(width: 24, height: 24).contentShape(Rectangle())
            }
            .buttonStyle(.plain).foregroundStyle(AcornColor.inkTertiary)
            .accessibilityLabel("Dismiss")
        }
        .padding(.leading, 14).padding(.trailing, 8).padding(.vertical, 6)
        .acornFloating(in: Capsule())
        .frame(maxWidth: 440)
        .padding(.horizontal, 16)
        .onHover { hovers = $0 }
        .task(id: hovers) {
            guard !hovers else { return }
            try? await Task.sleep(for: .seconds(voiceOver ? 20 : 7))
            if !Task.isCancelled, app.root.undo == offer { app.root.undo = nil }
        }
        .onAppear { Speak.now(offer.run == nil ? offer.text : String(localized: "\(offer.text). Undo is available.")) }
        .accessibilityElement(children: .contain)
    }
}
