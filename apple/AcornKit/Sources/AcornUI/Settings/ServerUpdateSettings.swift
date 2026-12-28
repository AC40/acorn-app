import SwiftUI

/// Settings › Server › Software update: looks for a new version,
/// installs it, and follows it through the restart of the server.
struct ServerUpdateGroup: View {
    @Environment(AcornStore.self) private var store
    var found = AppUpdate.shared
    @State private var status: ServerUpdate?
    @State private var error: AcornError?
    @State private var working = false
    /// The server does not answer: it starts again.
    @State private var away = false
    @State private var asks = false
    /// Whether this Mac follows the new choice of the server.
    @State private var asksMac = false
    /// Why the status could not be read. The group asks again by itself.
    @State private var readError: AcornError?
    private let follows: Bool

    init(status: ServerUpdate? = nil, away: Bool = false) {
        _status = State(initialValue: status)
        _away = State(initialValue: away)
        follows = status == nil
    }

    var body: some View {
        // Something must stand here, or the status would never be read.
        VStack(alignment: .leading, spacing: 0) {
            if let s = status {
                SettingsGroup(String(localized: "Software update")) {
                    content(s)
                    auto(s)
                    if s.canNightlies { nightlies(s) }
                    if let error { RowDivider(); ErrorMessageView(error).groupRow(vertical: Space.m) }
                }
            } else if let readError {
                SettingsGroup(String(localized: "Software update")) { ErrorMessageView(readError).groupRow(vertical: Space.m) }
            }
        }
        .animation(Motion.standard, value: status)
        .task { if follows { await follow() } }
    }

    private var offered: String? { status?.offered(deviceFound: status.flatMap { found.newer(than: $0.version) }) }

    /// On the button that asks: there the iPhone shows the question. After an
    /// update that failed only its own version may be known.
    private var question: Question {
        Question(asks: $asks, version: offered ?? status?.to ?? "", busy: status?.busy ?? []) { idle in run { try await store.api.updateServer(whenIdle: idle) } }
    }

    private struct Question: ViewModifier {
        @Binding var asks: Bool
        var version: String
        var busy: [String]
        var update: (_ whenIdle: Bool) -> Void

        func body(content: Content) -> some View {
            content.confirmationDialog("Update the server to Acorn \(version)?", isPresented: $asks, titleVisibility: .visible) {
                if busy.isEmpty {
                    Button("Update Now") { update(false) }
                } else {
                    Button("Update When Idle") { update(true) }
                    Button("Update Now", role: .destructive) { update(false) }
                }
            } message: {
                if busy.isEmpty {
                    Text("The server restarts for a minute or two. Your chats are preserved.")
                } else {
                    Text("Active now: \(ServerUpdateGroup.list(busy)). Updating interrupts running work and ends active calls; bots resume afterward.")
                }
            }
        }
    }

    @ViewBuilder private func content(_ s: ServerUpdate) -> some View {
        switch s.state {
        case .running:
            HStack(spacing: Space.m) {
                ProgressView().controlSize(.small).frame(width: textScaled(28))
                VStack(alignment: .leading, spacing: 2) {
                    Text("Installing Acorn \(s.to ?? "")").font(.acornBody).foregroundStyle(AcornColor.ink)
                    Text(away ? String(localized: "Restarting server. Acorn will reconnect automatically.") : s.step.map { "\($0)…" } ?? String(localized: "Starting…")).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                }
                Spacer(minLength: 0)
            }
            .groupRow(vertical: Space.m)
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier("server.update.running")
        case .waiting:
            SettingsRow(title: String(localized: "Waiting for bots to finish"), subtitle: s.busy.isEmpty ? String(localized: "Starting shortly.") : String(localized: "Active: \(Self.list(s.busy))")) {
                Button("Cancel") { run { try await store.api.forgetServerUpdate() } }.buttonStyle(.acornSecondary(small: true)).disabled(working)
            }
        case .failed:
            SettingsRow(icon: "exclamationmark.triangle.fill", iconTint: AcornColor.rust, title: String(localized: "Update failed"), subtitle: s.message) {
                HStack(spacing: 6) {
                    Button("Dismiss") { run { try await store.api.forgetServerUpdate() } }.buttonStyle(.acornSecondary(small: true))
                    if s.can { Button("Try Again…") { ask() }.buttonStyle(.acornSecondary(small: true)).modifier(question) }
                }
                .disabled(working).lineLimit(1).fixedSize()
            }
        case .idle, .done:
            if let new = offered {
                if s.can {
                    SettingsRow(title: String(localized: "Acorn \(new) is available"), subtitle: s.busy.isEmpty ? String(localized: "Restarts the server for a minute or two.") : String(localized: "Active: \(Self.list(s.busy))")) {
                        Button("Update…") { ask() }.buttonStyle(.acornPrimary(small: true)).disabled(working).accessibilityIdentifier("server.update").modifier(question)
                    }
                } else if s.command == nil {
                    // Its host or its developer updates it: there is nothing to do here.
                    SettingsRow(title: String(localized: "Acorn \(s.version)"), subtitle: [s.reason, s.hint].compactMap(\.self).joined(separator: " ")) { EmptyView() }
                } else {
                    byHand(String(localized: "Acorn \(new) is available"), [s.reason, s.hint].compactMap(\.self).joined(separator: " "), s.command)
                }
            } else {
                SettingsRow(title: s.state == .done ? String(localized: "Acorn \(s.to ?? s.version) is installed") : String(localized: "Acorn \(s.version)"),
                            subtitle: s.checkedAt != nil || found.latest != nil ? String(localized: "Up to date") : nil) {
                    Button(working ? "Checking…" : "Check Now") { run { try await store.api.lookForServerUpdate() } }
                        .buttonStyle(.acornSecondary(small: true)).disabled(working).accessibilityIdentifier("server.update.look")
                }
            }
        }
    }

    @ViewBuilder private func auto(_ s: ServerUpdate) -> some View {
        if s.canAuto {
            RowDivider()
            SettingsRow(title: String(localized: "Update automatically"), subtitle: s.nightlies ? String(localized: "Overnight when no bots are working.") : String(localized: "Overnight when no bots are working, one day after release.")) {
                Toggle("Update automatically", isOn: Binding(get: { status?.auto == true }, set: { on in run { try await store.api.setServerAutoUpdate(on) } }))
                    .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss).disabled(working).accessibilityIdentifier("server.update.auto")
            }
        } else if let hint = s.autoHint {
            RowDivider()
            byHand(String(localized: "Update automatically"), hint, s.autoCommand)
        }
    }

    private func nightlies(_ s: ServerUpdate) -> some View {
        Group {
            RowDivider()
            SettingsRow(title: String(localized: "Nightly versions"), subtitle: Self.nightlyText) {
                Toggle("Nightly versions", isOn: Binding(get: { status?.nightlies == true }, set: { on in choose(nightlies: on) }))
                    .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss).disabled(working).accessibilityIdentifier("server.update.nightlies")
            }
            #if os(macOS)
            .confirmationDialog(s.nightlies ? "Use nightly versions on this Mac, too?" : "Use only releases on this Mac, too?", isPresented: $asksMac, titleVisibility: .visible) {
                Button(s.nightlies ? "Use Nightly Versions" : "Use Releases") { Task { await found.answer(follow: true) } }
                Button(s.nightlies ? "Stay on Releases" : "Stay on Nightly", role: .cancel) { Task { await found.answer(follow: false) } }
            } message: {
                Text(s.nightlies ? "With them on both, the app and the server stay in step." : "This Mac keeps its version until the next release.")
            }
            #endif
            #if os(macOS)
            RowDivider()
            NightliesOnThisMac(update: found)
            #endif
        }
    }

    #if os(macOS)
    private static var nightlyText: String { String(localized: "Get new features on the server early. Less tested.") }
    #else
    private static var nightlyText: String { String(localized: "Get new features on the server early. Less tested. Each Mac has its own switch, and this iPhone gets its app from the Mac.") }
    #endif

    /// The server looks for a new version at once. This Mac asks whether to follow.
    private func choose(nightlies on: Bool) {
        run {
            let new = try await store.api.setServerNightlies(on)
            found.serverChose(nightlies: new.nightlies, server: store.account.serverURL.absoluteString)
            asksMac = found.question != nil
            Task { await UpdateNotice.shared.read() }
            return new
        }
    }

    private func byHand(_ title: String, _ text: String, _ command: String?) -> some View {
        HStack(alignment: .top, spacing: Space.m) {
            VStack(alignment: .leading, spacing: 3) {
                Text(title).font(.acornBody).foregroundStyle(AcornColor.ink)
                Text(text).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                if let command { CommandToCopy(command).padding(.top, 3) }
            }
            .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .groupRow(vertical: Space.s + 2)
        .accessibilityElement(children: .contain)
    }

    static func list(_ names: [String]) -> String {
        let shown = names.count > 4 ? Array(names.prefix(3)) + [String(localized: "\(names.count - 3) more")] : names
        return shown.formatted(.list(type: .and).locale(.app))
    }

    /// What works may have changed since the page opened.
    private func ask() {
        Task {
            await read()
            asks = true
        }
    }

    private func follow() async {
        await read()
        while !Task.isCancelled {
            let state = status?.state
            try? await Task.sleep(for: .seconds(state == .running ? 1.5 : 10))
            // Also after the app was offline when the page opened.
            if state == .running || state == .waiting || status == nil { await read() }
        }
    }

    private func read() async {
        do {
            let before = status?.state
            let s = try await store.api.serverUpdate()
            status = s
            away = false
            readError = nil
            if before == .running, s.state == .done { await store.refreshAll() }
        } catch {
            guard !Task.isCancelled else { return }
            readError = AcornError.from(error)
            if status?.state == .running { away = true }
        }
    }

    private func run(_ call: @escaping () async throws -> ServerUpdate) {
        guard !working else { return }
        working = true
        error = nil
        Task {
            do { status = try await call() } catch { self.error = AcornError.from(error) }
            working = false
        }
    }
}

#if os(macOS)
/// The choice of this Mac, on the page of the server and in About.
struct NightliesOnThisMac: View {
    var update = AppUpdate.shared

    var body: some View {
        SettingsRow(title: String(localized: "Nightly versions on this Mac"), subtitle: String(localized: "Get new features in the app early. An iPhone that this Mac updates follows.")) {
            Toggle("Nightly versions on this Mac", isOn: Binding(get: { update.nightlies }, set: { on in Task { await update.setNightlies(on) } }))
                .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss).accessibilityIdentifier("update.nightlies.mac")
        }
    }
}
#endif
