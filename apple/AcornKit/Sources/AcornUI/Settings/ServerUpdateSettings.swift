import SwiftUI

/// Settings › Server & Devices › Server update: looks for a new version,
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
                SettingsGroup(String(localized: "Server update"), footer: s.state == .running ? nil : String(localized: "Before an update the server makes a backup. If the new version does not start, the one from before comes back.")) {
                    content(s)
                    auto(s)
                    if s.canNightlies { nightlies(s) }
                    if let error { RowDivider(); ErrorMessageView(error).groupRow(vertical: Space.m) }
                }
            } else if let readError {
                SettingsGroup(String(localized: "Server update")) { ErrorMessageView(readError).groupRow(vertical: Space.m) }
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
                    Text("The server is away for a minute or two. Your chats stay as they are.")
                } else {
                    Text("Working now: \(ServerUpdateGroup.list(busy)). An update interrupts it. Bots go on with their work afterwards, but a call ends.")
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
                    Text(away ? String(localized: "The server starts again. The app connects by itself.") : s.step.map { "\($0)…" } ?? String(localized: "Starting…")).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                }
                Spacer(minLength: 0)
            }
            .groupRow(vertical: Space.m)
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier("server.update.running")
        case .waiting:
            SettingsRow(icon: "clock", title: String(localized: "The update waits until the bots are done"), subtitle: s.busy.isEmpty ? String(localized: "It starts in a moment.") : String(localized: "Working now: \(Self.list(s.busy))")) {
                Button("Cancel") { run { try await store.api.forgetServerUpdate() } }.buttonStyle(.acornSecondary(small: true)).disabled(working)
            }
        case .failed:
            SettingsRow(icon: "exclamationmark.triangle.fill", iconTint: AcornColor.rust, title: String(localized: "The update did not work"), subtitle: s.message) {
                HStack(spacing: 6) {
                    Button("Dismiss") { run { try await store.api.forgetServerUpdate() } }.buttonStyle(.acornSecondary(small: true))
                    if s.can { Button("Try Again…") { ask() }.buttonStyle(.acornSecondary(small: true)).modifier(question) }
                }
                .disabled(working).lineLimit(1).fixedSize()
            }
        case .idle, .done:
            if let new = offered {
                if s.can {
                    SettingsRow(icon: "arrow.down.circle", title: String(localized: "Acorn \(new) is there"), subtitle: s.busy.isEmpty ? String(localized: "The server is away for a minute or two.") : String(localized: "Working now: \(Self.list(s.busy))")) {
                        Button("Update…") { ask() }.buttonStyle(.acornPrimary(small: true)).disabled(working).accessibilityIdentifier("server.update").modifier(question)
                    }
                } else {
                    byHand(String(localized: "Acorn \(new) is there"), [s.reason, s.hint].compactMap(\.self).joined(separator: " "), s.command)
                }
            } else {
                SettingsRow(icon: s.state == .done ? "checkmark.circle.fill" : "arrow.down.circle", iconTint: s.state == .done ? AcornColor.moss : AcornColor.accent,
                            title: s.state == .done ? String(localized: "Acorn \(s.to ?? s.version) is installed") : String(localized: "Acorn \(s.version)"),
                            subtitle: s.checkedAt != nil || found.latest != nil ? String(localized: "This is the newest version.") : String(localized: "Look for a newer version.")) {
                    Button(working ? "Looking…" : "Look Now") { run { try await store.api.lookForServerUpdate() } }
                        .buttonStyle(.acornSecondary(small: true)).disabled(working).accessibilityIdentifier("server.update.look")
                }
            }
        }
    }

    @ViewBuilder private func auto(_ s: ServerUpdate) -> some View {
        if s.canAuto {
            RowDivider(inset: 52)
            SettingsRow(icon: "moon.zzz", title: String(localized: "Update automatically"), subtitle: s.nightlies ? String(localized: "At night, when no bot works.") : String(localized: "At night, a day after a version comes out, when no bot works.")) {
                Toggle("Update automatically", isOn: Binding(get: { status?.auto == true }, set: { on in run { try await store.api.setServerAutoUpdate(on) } }))
                    .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss).disabled(working).accessibilityIdentifier("server.update.auto")
            }
        } else if let hint = s.autoHint {
            RowDivider(inset: 52)
            byHand(String(localized: "Update automatically"), hint, s.autoCommand)
        }
    }

    private func nightlies(_ s: ServerUpdate) -> some View {
        Group {
            RowDivider(inset: 52)
            SettingsRow(icon: "sparkles", title: String(localized: "Nightly versions"), subtitle: s.nightlies
                ? String(localized: "The server and its apps get new things early. If you turn this off, the version you have stays until the next release.")
                : String(localized: "New things before the next release, for the server and its apps. Less tested, so expect faults.")) {
                Toggle("Nightly versions", isOn: Binding(get: { status?.nightlies == true }, set: { on in choose(nightlies: on) }))
                    .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss).disabled(working).accessibilityIdentifier("server.update.nightlies")
            }
        }
    }

    /// The server looks for a new version at once, and so does this device.
    private func choose(nightlies on: Bool) {
        run {
            let new = try await store.api.setServerNightlies(on)
            Task {
                await found.follow(nightlies: new.nightlies)
                await UpdateNotice.shared.read()
            }
            return new
        }
    }

    private func byHand(_ title: String, _ text: String, _ command: String?) -> some View {
        HStack(alignment: .top, spacing: Space.m) {
            SymbolTile("arrow.down.circle", tint: AcornColor.accent)
            VStack(alignment: .leading, spacing: 3) {
                Text(title).font(.acornBody).foregroundStyle(AcornColor.ink)
                Text(text).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                if let command { CommandToCopy(command).padding(.top, 3) }
            }
            .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .padding(.horizontal, Space.m).padding(.vertical, Space.s + 2)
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
