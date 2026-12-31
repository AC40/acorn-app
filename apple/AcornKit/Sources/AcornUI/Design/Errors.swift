import AcornBlob
import AcornKit
import SwiftUI

struct ErrorMessageView: View {
    @Environment(AcornStore.self) private var store: AcornStore?
    var error: AcornError
    var retry: (() -> Void)?
    var reload: (() async -> Void)?

    init(_ error: AcornError, retry: (() -> Void)? = nil) {
        self.error = error
        self.retry = retry
    }

    init(_ error: AcornError, reload: @escaping () async -> Void) {
        self.error = error
        self.reload = reload
    }

    static func reloadsBySelf(_ error: AcornError, wasConnected: Bool, isConnected: Bool) -> Bool { error.canWait && !wasConnected && isConnected }

    private var tryAgain: (() -> Void)? {
        if let retry { return retry }
        guard let reload else { return nil }
        return { Task { await reload() } }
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
            if let tryAgain {
                Button("Try Again", action: tryAgain).buttonStyle(.acornSecondary(small: true))
            }
        }
        .padding(Space.m)
        .acornSurface(AcornColor.rust.opacity(0.08), radius: Radius.m, stroke: AcornColor.rust.opacity(0.22))
        .onChange(of: reload != nil && store?.streamState == .connected) { was, now in
            if let reload, Self.reloadsBySelf(error, wasConnected: was, isConnected: now) { Task { await reload() } }
        }
    }
}

extension ErrorMessageView {
    func closable(_ close: @escaping () -> Void) -> some View {
        overlay(alignment: .topTrailing) {
            Button { withAnimation(Motion.fade) { close() } } label: { Image(systemName: "xmark") }
                .buttonStyle(.acornIcon(size: 22)).padding(6)
                .help("Close").accessibilityLabel("Close the message")
        }
    }
}

struct ErrorBesideBanner: Equatable {
    var error: AcornError?
    var isSaidByBanner = false

    init(_ error: AcornError?, isLostLoad: Bool, _ state: StreamState) {
        self.error = error
        guard let error, error.isLostConnection, ConnectionBanner.message(state) != nil else { return }
        if isLostLoad { isSaidByBanner = true } else { self.error = .unfinished }
    }
}

struct ErrorToast: View {
    private struct Showing: Equatable {
        var error: AcornError?
        var reports: Int
    }

    var error: AcornError?
    var reports: Int
    var isSaidElsewhere: Bool
    var clear: () -> Void

    init(_ error: AcornError?, reports: Int, isSaidElsewhere: Bool = false, clear: @escaping () -> Void) {
        self.error = error
        self.reports = reports
        self.isSaidElsewhere = isSaidElsewhere
        self.clear = clear
    }

    var body: some View {
        ZStack { if let error, !isSaidElsewhere { card(error).transition(.toastFromTop) } }
            .task(id: error) {
                if let error, !isSaidElsewhere { Speak.now(error) }
            }
            .task(id: Showing(error: error, reports: reports)) {
                guard error != nil else { return }
                guard (try? await Task.sleep(for: .seconds(6))) != nil else { return }
                clear()
            }
    }

    private func card(_ e: AcornError) -> some View {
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
    }
}
