import SwiftUI

/// Settings › Server & Devices › Check Server: the checks of "acorn doctor".
/// Problems are in sight, the rest unfolds.
struct ServerCheckGroup: View {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var checks: [ServerCheck]?
    @State private var error: AcornError?
    @State private var working = false
    @State private var showsAll = false

    init(checks: [ServerCheck]? = nil, showsAll: Bool = false) {
        _checks = State(initialValue: checks)
        _showsAll = State(initialValue: showsAll)
    }

    private var problems: [ServerCheck] { (checks ?? []).filter { $0.state != .ok }.sorted { $0.state == .fail && $1.state != .fail } }
    private var fine: [ServerCheck] { (checks ?? []).filter { $0.state == .ok } }

    var body: some View {
        SettingsGroup(String(localized: "Check Server")) {
            summary
            ForEach(problems) { c in
                RowDivider(inset: 52)
                ServerCheckRow(check: c, busy: working, open: { open($0) }, fix: { work { try await store.api.fixServer(c.id) } })
            }
            if showsAll {
                ForEach(fine) { c in
                    RowDivider(inset: 52)
                    ServerCheckRow(check: c, busy: working, open: { _ in }, fix: {})
                }
            }
            if !fine.isEmpty {
                RowDivider(inset: 52)
                Button(showsAll ? "Show Only Problems" : "Show All Checks") { Motion.toggle(opening: !showsAll) { showsAll.toggle() } }
                    .buttonStyle(.acornSecondary(small: true)).groupRow(vertical: Space.m)
            }
            if let error { RowDivider(); ErrorMessageView(error).groupRow(vertical: Space.m) }
        }
        .animation(Motion.standard, value: checks)
        .task(id: store.streamState == .connected) {
            if checks == nil, store.streamState == .connected { work { try await store.api.checkServer() } }
        }
    }

    private var summary: some View {
        SettingsRow(icon: icon, iconTint: tint, title: title, subtitle: checks == nil ? String(localized: "Data, disk, agents, sandbox and backups") : problems.isEmpty ? String(localized: "\(fine.count) checks are fine") : String(localized: "\(fine.count) other checks are fine")) {
            if working {
                ProgressView().controlSize(.small).accessibilityLabel("Checking")
            } else {
                Button(checks == nil ? "Check Now" : "Check Again") { work { try await store.api.checkServer() } }
                    .buttonStyle(.acornSecondary(small: true)).keepsOneLine()
                    .disabled(store.streamState != .connected)
                    .accessibilityIdentifier("server.check")
            }
        }
    }

    private var title: String {
        guard checks != nil else { return working ? String(localized: "Checking the server…") : String(localized: "Not checked yet") }
        return problems.isEmpty ? String(localized: "Everything looks good") : problems.count == 1 ? String(localized: "1 thing needs attention") : String(localized: "\(problems.count) things need attention")
    }
    private var icon: String { checks == nil ? "stethoscope" : problems.isEmpty ? "checkmark.seal.fill" : "exclamationmark.triangle.fill" }
    private var tint: Color {
        guard checks != nil else { return AcornColor.accent }
        return problems.isEmpty ? AcornColor.moss : problems.contains { $0.state == .fail } ? AcornColor.rust : AcornColor.amber
    }

    private func work(_ call: @escaping () async throws -> [ServerCheck]) {
        guard !working else { return }
        working = true
        error = nil
        Task {
            do { checks = try await call() } catch { self.error = AcornError.from(error) }
            working = false
        }
    }

    private func open(_ page: ServerCheck.Page) {
        switch page {
        case .backups: app.openSettings(.init(.backup, group: String(localized: "Automatic backups")))
        case .copies: app.openSettings(.init(.backup, group: String(localized: "Copy to another place")))
        case .storage: app.openSettings(.init(.backup, group: String(localized: "Disk of the server")))
        case .agents: app.openSettings(.init(.agents, group: String(localized: "Agents")))
        case .unknown: break
        }
    }
}

/// One check, with one way to mend it.
struct ServerCheckRow: View {
    var check: ServerCheck
    var busy: Bool
    var open: (ServerCheck.Page) -> Void
    var fix: () -> Void

    var body: some View {
        HStack(alignment: .top, spacing: Space.m) {
            Image(systemName: symbol).font(.system(size: 13, weight: .semibold)).foregroundStyle(tint)
                .frame(width: textScaled(28)).padding(.top, 2)
                .accessibilityLabel(check.state == .ok ? "Fine" : check.state == .warn ? "Warning" : "Problem")
            VStack(alignment: .leading, spacing: 3) {
                Text(check.name).font(.acornBody).foregroundStyle(AcornColor.ink)
                Text(check.message).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).textSelection(.enabled)
                if let hint = check.hint { Text(hint).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary) }
                action.padding(.top, 3)
            }
            .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .groupRow(vertical: Space.s + 2)
        .accessibilityElement(children: .contain)
    }

    @ViewBuilder private var action: some View {
        if check.canFix {
            Button("Fix It", action: fix).buttonStyle(.acornSecondary(small: true)).disabled(busy)
        } else if let page = check.page, page != .unknown {
            Button("Open Settings") { open(page) }.buttonStyle(.acornSecondary(small: true))
        } else if let command = check.command {
            CommandToCopy(command)
        }
    }

    private var symbol: String {
        switch check.state {
        case .ok: "checkmark.circle.fill"
        case .warn: "exclamationmark.triangle.fill"
        case .fail: "xmark.octagon.fill"
        }
    }
    private var tint: Color {
        switch check.state {
        case .ok: AcornColor.moss
        case .warn: AcornColor.amber
        case .fail: AcornColor.rust
        }
    }
}

/// A command for a shell of the server, with a button that copies it.
struct CommandToCopy: View {
    var command: String
    init(_ command: String) { self.command = command }

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Space.s) {
            Text(command).font(.acornMono).foregroundStyle(AcornColor.ink).textSelection(.enabled)
            Button("Copy") { Clipboard.copy(command); Haptics.success() }.buttonStyle(.acornSecondary(small: true))
                .accessibilityLabel("Copy the command")
        }
    }
}
