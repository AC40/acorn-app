import AcornKit
import SwiftUI

struct LimitSettingsView: View {
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @State private var error: AcornError?
    @State private var loadError: AcornError?

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            if let state = store.botLimits {
                SettingsGroup(String(localized: "Default bot limits"), footer: LimitWords.footer(state)) {
                    LimitRows(state: state, own: state.all, below: state.defaults, standard: String(localized: "Default"), save: save)
                }
                if let error { ErrorMessageView(error) }
                BotsWithOwn(what: .limits)
                now(state)
            } else if let loadError {
                ErrorMessageView(loadError)
            } else {
                ProgressView().frame(maxWidth: .infinity).padding(.vertical, 40)
            }
        }
        .task {
            while !Task.isCancelled {
                do { try await store.loadBotLimits(); loadError = nil } catch { if !Task.isCancelled { loadError = AcornError.from(error) } }
                try? await Task.sleep(for: .seconds(5))
            }
        }
    }

    @ViewBuilder private func now(_ state: BotLimitsState) -> some View {
        let bots = store.bots.filter { state.usage[$0.id] != nil }
        if !bots.isEmpty {
            SettingsGroup(String(localized: "Current usage")) {
                ForEach(Array(bots.enumerated()), id: \.element.id) { i, bot in
                    if i > 0 { RowDivider(inset: 52) }
                    Button { app.openBotSettings(bot.id, .access) } label: {
                        HStack(spacing: Space.m) {
                            BlobView(avatar: bot.avatar, animated: false).frame(width: 28, height: 28)
                            VStack(alignment: .leading, spacing: 2) {
                                WrappingName(bot.name).font(.acornBody).foregroundStyle(AcornColor.ink)
                                Text(LimitWords.usage(state.usage[bot.id]!)).font(.acornCaption.monospacedDigit()).foregroundStyle(AcornColor.inkSecondary)
                            }
                            Spacer(minLength: Space.s)
                            RowChevron()
                        }
                        .padding(.horizontal, Space.m).padding(.vertical, 7)
                        .contentShape(Rectangle())
                        .accessibilityElement(children: .combine)
                    }
                    .buttonStyle(.acornRow)
                }
            }
        }
    }

    private func save(_ limits: BotLimits) {
        error = nil
        Task { do { try await store.saveBotLimits(limits) } catch { self.error = AcornError.from(error) } }
    }
}

struct BotLimitsGroup: View {
    var bot: Bot
    @Environment(AcornStore.self) private var store
    @State private var error: AcornError?

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if let state = store.botLimits {
                SettingsGroup(String(localized: "Limits"), footer: state.usage[bot.id].map { String(localized: "Current usage: \(LimitWords.usage($0)).") }) {
                    LimitRows(state: state, own: bot.limits ?? BotLimits(), below: state.forAll, standard: String(localized: "Default"), save: save)
                    BotOwnNote(what: .limits, bot: bot)
                }
            }
            if let error { ErrorMessageView(error) }
        }
        .loads { do { try await store.loadBotLimits() } catch { if !Task.isCancelled { self.error = AcornError.from(error) } } }
    }

    private func save(_ limits: BotLimits) {
        error = nil
        Task { do { _ = try await store.updateBot(bot.id, BotPatch(limits: limits)) } catch { self.error = AcornError.from(error) } }
    }
}

private struct LimitRows: View {
    var state: BotLimitsState
    var own: BotLimits
    var below: BotLimits
    var standard: String
    var save: (BotLimits) -> Void

    var body: some View {
        if state.can.contains(.memory) {
            row(LocalizedStringResource("Memory (RAM)", defaultValue: "Memory"), "Stops the bot’s largest process if exceeded.", \.memory, LimitWords.memory(state.machine.memory), LimitWords.bytes)
        }
        if state.can.contains(.processes) {
            RowDivider()
            row("Processes", "Maximum concurrent processes per bot.", \.processes, [256, 512, 1024, 2048, 4096, 8192], { $0.formatted() })
        }
        if state.can.contains(.cpu) {
            RowDivider()
            row("CPU", "Share of total CPU. The server always takes priority.", \.cpu, [10, 25, 50, 75], { "\($0)%" })
        }
        if state.can.contains(.disk) {
            RowDivider()
            row("Disk", "Bot folder size before showing a warning.", \.disk, LimitWords.disk(state.machine.disk), LimitWords.bytes)
            RowDivider()
            Toggle(isOn: Binding(get: { own.diskStop ?? below.diskStop ?? false }, set: { on in change { $0.diskStop = on == (below.diskStop ?? false) ? nil : on } })) {
                VStack(alignment: .leading, spacing: 1) {
                    Text("Stop processes over disk limit").font(.acornBody).foregroundStyle(AcornColor.ink)
                    Text("Only while disk usage keeps growing, so the bot can clean up.").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .toggleStyle(.switch).tint(AcornColor.moss)
            .groupRow(vertical: 10)
            .spokenAsOneSwitch()
            .accessibilityIdentifier("limits.diskStop")
        }
    }

    private func row(_ title: LocalizedStringResource, _ subtitle: LocalizedStringResource, _ key: WritableKeyPath<BotLimits, Int64?>, _ choices: [Int64], _ text: @escaping (Int64) -> String) -> some View {
        let word = { (n: Int64?) in n.map { $0 == 0 ? String(localized: "No limit") : text($0) } ?? "\(standard) (\((below[keyPath: key] ?? 0) == 0 ? String(localized: "no limit") : text(below[keyPath: key]!)))" }
        let shown = own[keyPath: key]
        let all = Set(choices + [shown].compactMap { $0 }.filter { $0 != 0 }).sorted()
        return SettingsRow(title: title.text, subtitle: subtitle.text) {
            PopUpPicker(title.text, selection: Binding(get: { shown }, set: { n in change { $0[keyPath: key] = n } })) {
                Text(word(nil)).tag(Int64?.none)
                ForEach(all, id: \.self) { Text(word($0)).tag(Int64?.some($0)) }
                Text(word(0)).tag(Int64?.some(0))
            }
            .accessibilityIdentifier("limits.\(title.key.lowercased())")
        }
    }

    private func change(_ edit: (inout BotLimits) -> Void) {
        var next = own
        edit(&next)
        if next != own { save(next) }
    }
}

enum LimitWords {
    static func bytes(_ n: Int64) -> String { ByteCountFormatter.string(fromByteCount: n, countStyle: .memory) }

    static func memory(_ machine: Int64) -> [Int64] { steps([1, 2, 4, 8, 16, 32, 64, 128], machine) }
    static func disk(_ machine: Int64) -> [Int64] { steps([5, 10, 20, 50, 100, 200, 500, 1000], machine) }
    private static func steps(_ gb: [Int64], _ most: Int64) -> [Int64] { gb.map { $0 << 30 }.filter { $0 <= most } }

    static func usage(_ u: BotLimitsState.Usage) -> String {
        var parts = [u.processes == 0 ? String(localized: "idle") : u.processes == 1 ? String(localized: "\(bytes(u.memory)) RAM, 1 process") : String(localized: "\(bytes(u.memory)) RAM, \(u.processes) processes")]
        if u.disk >= 0 { parts.append(String(localized: "folder \(bytes(u.disk))")) }
        return parts.joined(separator: " · ")
    }

    static func footer(_ s: BotLimitsState) -> String {
        let machine = String(localized: "Server: \(bytes(s.machine.memory)) RAM, \(s.machine.processors) CPUs. Background tasks and side questions count toward their bot.")
        return s.kind == .watch
            ? machine + " " + String(localized: "Usage is checked every 2 seconds, so sudden spikes may briefly exceed limits.")
            : machine
    }
}
