import AcornBlob
import AcornKit
import SwiftUI

/// Shows an error the way the server wrote it: message, then hint.
struct ErrorMessageView: View {
    var error: AcornError
    var retry: (() -> Void)?

    init(_ error: AcornError, retry: (() -> Void)? = nil) {
        self.error = error
        self.retry = retry
    }

    var body: some View {
        HStack(alignment: .top, spacing: Space.s) {
            Image(systemName: "exclamationmark.triangle.fill")
                .accessibilityLabel("Error")
                .foregroundStyle(AcornColor.rust)
                .font(.system(size: 13, weight: .semibold))
                .padding(.top, 1)
            VStack(alignment: .leading, spacing: 3) {
                Text(error.message).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("error.message")
                if let hint = error.hint, !hint.isEmpty {
                    Text(markdown: hint).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            // A window asks for the smallest size of its content. Without a
            // least width the words stand in a column of single letters there,
            // and above the message field that made the window far too high.
            .frame(minWidth: 180, maxWidth: .infinity, alignment: .leading)
            .textSelection(.enabled)
            if let retry {
                Button("Try Again", action: retry).buttonStyle(.acornSecondary(small: true))
            }
        }
        .padding(Space.m)
        .acornSurface(AcornColor.rust.opacity(0.08), radius: Radius.m, stroke: AcornColor.rust.opacity(0.22))
    }
}

/// A transient banner for background errors (auto-dismisses).
struct ErrorToast: View {
    var error: AcornError?
    /// It was closed, or its time is over.
    var clear: () -> Void

    init(_ error: AcornError?, clear: @escaping () -> Void) {
        self.error = error
        self.clear = clear
    }

    var body: some View {
        if let e = error {
            HStack(spacing: Space.s) {
                Image(systemName: "exclamationmark.circle.fill").foregroundStyle(AcornColor.rust)
                VStack(alignment: .leading, spacing: 1) {
                    Text(e.message).font(.acornCallout.weight(.semibold))
                    if let hint = e.hint { Text(markdown: hint).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary) }
                }
                Spacer(minLength: 0)
                Button(action: clear) { Image(systemName: "xmark").font(.system(size: 10, weight: .bold)) }
                    .buttonStyle(.plain).foregroundStyle(AcornColor.inkTertiary)
                    .accessibilityLabel("Dismiss")
            }
            .padding(.horizontal, Space.m).padding(.vertical, Space.s + 2)
            .frame(maxWidth: 460)
            .acornFloating(in: RoundedRectangle(cornerRadius: Radius.l, style: .continuous))
            .padding(Space.m)
            // Comes down 8 points. `.move(edge: .top)` moved it by its whole
            // height, over the toolbar.
            .transition(.toastFromTop)
            .task(id: e) {
                Speak.now(e)
                // Another error took its place, or the view is gone: not ours to clear.
                guard (try? await Task.sleep(for: .seconds(6))) != nil else { return }
                clear()
            }
        }
    }
}
