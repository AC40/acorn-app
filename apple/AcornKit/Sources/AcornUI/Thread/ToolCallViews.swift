import SwiftUI

extension ToolKind {
    var symbol: String {
        switch self {
        case .read: return "doc.text"
        case .edit: return "pencil"
        case .delete: return "trash"
        case .move: return "arrow.right.doc.on.clipboard"
        case .search: return "magnifyingglass"
        case .execute: return "terminal"
        case .think: return "sparkle"
        case .fetch: return "globe"
        case .mcp: return "puzzlepiece.extension"
        case .acorn: return "leaf"
        case .computer: return "desktopcomputer"
        case .other: return "wrench.and.screwdriver"
        }
    }

    var tint: Color {
        switch self {
        case .read, .search: return AcornColor.sky
        case .edit, .move: return AcornColor.accent
        case .delete: return AcornColor.rust
        case .execute: return AcornColor.ink
        case .fetch: return AcornColor.sky
        case .mcp: return AcornColor.plum
        case .acorn: return AcornColor.moss
        case .computer: return AcornColor.amber
        case .think, .other: return AcornColor.inkSecondary
        }
    }
}

struct WorkGroupView: View {
    var items: [Item]
    var bot: Bot
    @State private var collapsed: Bool?
    @AppStorage(ThreadDisplay.key) private var display = ThreadDisplay()
    @Environment(\.threadKind) private var kind
    @Environment(ThreadWork.self) private var work: ThreadWork?
    @State private var staysOpen = false

    static let staysOpenFor = Duration.milliseconds(1500)

    private var tools: [Item] { items.filter { $0.kind == .toolCall } }
    private var isRunning: Bool { tools.contains { if case .toolCall(let t) = $0.payload { return t.isRunning } ; return false } }
    private var asLine: Bool { display.toolCalls == .line }
    private var isUnderWay: Bool { isRunning || (work?.step != nil && work?.step == items.last?.id) }
    private var defaultCollapsed: Bool { asLine || (tools.count > 4 && !isUnderWay && !staysOpen) }
    private var hasHeader: Bool { asLine || tools.count > 1 }

    var body: some View {
        steps
            .onChange(of: isUnderWay, initial: true) { _, now in if now { staysOpen = true } }
            .task(id: isUnderWay) {
                guard !isUnderWay, staysOpen else { return }
                try? await Task.sleep(for: Self.staysOpenFor)
                guard !Task.isCancelled else { return }
                withAnimation(Motion.close) { staysOpen = false }
            }
    }

    @ViewBuilder private var steps: some View {
        let isCollapsed = hasHeader && (collapsed ?? defaultCollapsed)
        if asLine && isCollapsed {
            Button { Motion.toggle(opening: true) { collapsed = false } } label: {
                HStack(spacing: 6) {
                    if isRunning { ProgressView().controlSize(.mini) } else {
                        Image(systemName: "checklist").font(.system(size: 9, weight: .semibold))
                    }
                    Text(summary)
                    Image(systemName: "chevron.right").font(.system(size: 8, weight: .bold))
                }
                .font(.acornMicro)
                .foregroundStyle(AcornColor.inkTertiary)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help("Show the steps")
            .accessibilityLabel("\(summary). Show the steps")
            .transition(.opacity.animation(Motion.fade))
        } else {
            card(isCollapsed: isCollapsed)
                .transition(asLine ? .reveal : .identity)
        }
    }

    private func card(isCollapsed: Bool) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            if hasHeader {
                Button { Motion.toggle(opening: isCollapsed) { collapsed = !isCollapsed } } label: {
                    HStack(spacing: 6) {
                        if isRunning { ProgressView().controlSize(.mini) } else {
                            Image(systemName: "checklist").font(.system(size: 10, weight: .semibold))
                        }
                        Text(summary).font(.acornCaption.weight(.medium))
                        Spacer()
                        Image(systemName: "chevron.down").font(.system(size: 8, weight: .bold)).rotationEffect(.degrees(isCollapsed ? 0 : 180))
                    }
                    .foregroundStyle(AcornColor.inkSecondary)
                    .padding(.horizontal, 12).padding(.vertical, 8)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
            }
            if !isCollapsed {
                VStack(alignment: .leading, spacing: 0) {
                    if hasHeader { RowDivider(inset: 0) }
                    ForEach(Array(items.enumerated()), id: \.element.id) { idx, item in
                        if idx > 0 { RowDivider(inset: 40) }
                        if case .toolCall(let call) = item.payload {
                            ToolCallRow(item: item, call: call)
                        } else if item.kind == .thinking {
                            ThinkingView(item: item).padding(.horizontal, 12).padding(.vertical, 8)
                        }
                    }
                }
                .transition(.reveal)
            }
        }
        .acornSurface(radius: Radius.l)
        .environment(\.workBotId, kind.filesOwner(bot))
    }

    var summary: String {
        let failed = tools.filter { if case .toolCall(let t) = $0.payload { return t.hasFailed }; return false }.count
        let n = tools.count
        let s = isRunning ? n == 1 ? String(localized: "Working · 1 step") : String(localized: "Working · \(n) steps") : n == 1 ? String(localized: "Used 1 tool") : String(localized: "Used \(n) tools")
        return failed > 0 ? "\(s) · " + String(localized: "\(failed) failed") : s
    }
}

struct ToolCallRow: View {
    var item: Item
    var call: ToolCallData
    @State private var expanded = false

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 0) {
            Button { Motion.toggle(opening: !expanded) { expanded.toggle() } } label: {
                HStack(spacing: 10) {
                    SymbolTile(call.agent == nil ? call.kind.symbol : "person.2.fill", tint: tint, size: 22)
                    VStack(alignment: .leading, spacing: 1) {
                        Text(title).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(1).truncationMode(.middle)
                        if let sub = subtitle {
                            Text(sub).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary).lineLimit(1).truncationMode(.middle)
                        }
                    }
                    Spacer(minLength: 6)
                    if let checked = call.checked, !checked.isEmpty {
                        Image(systemName: "checkmark.shield").font(.system(size: 11)).foregroundStyle(AcornColor.moss)
                            .help("Looked at by the safety check: \(checked)").accessibilityLabel("Looked at by the safety check")
                    }
                    if let diff = call.diff { DiffStat(diff: .of(diff)) }
                    if call.kind == .execute || call.agent != nil { WorkClock(call: call) }
                    ToolStatusIcon(status: call.status, stopped: call.wasStopped)
                    Image(systemName: "chevron.right").font(.system(size: 8, weight: .bold)).foregroundStyle(AcornColor.inkTertiary)
                        .rotationEffect(.degrees(expanded ? 90 : 0))
                }
                .padding(.horizontal, 10).padding(.vertical, 7)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .combine)
            .accessibilityHint(expanded ? "Hide details" : "Show details")
            if call.canStop == true, call.isRunning {
                StopWorkButton(item: item, isAgent: call.agent != nil).padding(.trailing, 8).transition(.pop)
            }
            }
            .animation(Motion.quick, value: call.canStop)

            if expanded {
                detail
                    .padding(.horizontal, 10).padding(.bottom, 10).padding(.leading, 32)
                    .transition(.reveal)
            }
        }
    }

    private var tint: Color { call.agent == nil ? call.kind.tint : AcornColor.plum }

    @ViewBuilder private var detail: some View {
        if let agent = call.agent { SubagentDetail(agent: agent) } else { ToolCallDetail(call: call) }
    }

    var title: String {
        if let agent = call.agent, !agent.name.isEmpty { return agent.name }
        let shown = ToolTitle.display(title: call.title, server: call.server, tool: call.tool).title
        return shown.isEmpty ? call.kind.title : shown
    }

    var subtitle: String? {
        if let agent = call.agent { return agent.line }
        if call.wasStopped { return String(localized: "Stopped") }
        if let where_ = ToolTitle.display(title: call.title, server: call.server, tool: call.tool).subtitle { return where_ }
        if let loc = call.locations.first { return ToolTitle.shortPath(loc.path) + (loc.line.map { ":\($0)" } ?? "") }
        return nil
    }
}

struct DiffStat: View {
    var diff: LineDiff
    var body: some View {
        HStack(spacing: 4) {
            Text("+\(diff.added)").foregroundStyle(AcornColor.moss)
            Text("−\(diff.removed)").foregroundStyle(AcornColor.rust)
        }
        .font(.system(size: 10.5, weight: .semibold, design: .monospaced))
    }
}

struct ToolCallDetail: View {
    var call: ToolCallData

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            if let checked = call.checked, !checked.isEmpty {
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Image(systemName: "checkmark.shield").font(.system(size: 10.5, weight: .semibold)).foregroundStyle(AcornColor.moss).accessibilityHidden(true)
                    Text("\(Text("The safety check let it pass.").fontWeight(.semibold)) \(checked)")
                        .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                }
                .accessibilityElement(children: .combine)
            }
            if let diff = call.diff {
                DiffView(diff: diff)
            }
            if let input = call.input, !input.isNull {
                LabeledSection(String(localized: "Input")) {
                    if let cmd = input["command"]?.stringValue ?? input["cmd"]?.stringValue {
                        CodeBlockView(code: cmd, language: "sh", maxHeight: 200)
                    } else {
                        CodeBlockView(code: input.prettyJSON, language: "json", maxHeight: 220)
                    }
                }
            }
            if let output = call.output, !output.isEmpty {
                LabeledSection(call.status == .failed ? String(localized: "Error") : String(localized: "Output")) {
                    let shown = ToolOutput.unfenced(output)
                    CodeBlockView(code: shown.code, language: shown.language, maxHeight: 260)
                }
            }
            if !call.locations.isEmpty, call.locations.count > 1 || call.diff == nil {
                LabeledSection(call.locations.count == 1 ? String(localized: "File (document)", defaultValue: "File") : String(localized: "Files")) {
                    VStack(alignment: .leading, spacing: 3) {
                        ForEach(call.locations, id: \.self) { loc in
                            FilePathLabel(path: loc.path, line: loc.line)
                        }
                    }
                }
            }
        }
    }
}

struct DiffView: View {
    var diff: FileDiff
    private static let shown = 400

    var body: some View {
        let changes = LineDiff.of(diff)
        VStack(alignment: .leading, spacing: 0) {
            HStack {
                Image(systemName: "doc.text").font(.system(size: 10))
                FilePathLabel(path: diff.path, font: .acornMicro)
                Spacer()
                DiffStat(diff: changes)
            }
            .foregroundStyle(AcornColor.inkSecondary)
            .padding(.horizontal, 10).padding(.vertical, 6)
            .background(AcornColor.sunken)
            ScrollView([.horizontal, .vertical]) {
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(Array(changes.lines.prefix(Self.shown).enumerated()), id: \.offset) { _, line in
                        switch line {
                        case .same(let text): row(" ", text, AcornColor.inkTertiary, .clear)
                        case .added(let text): row("+", text, AcornColor.moss, AcornColor.moss.opacity(0.12))
                        case .removed(let text): row("−", text, AcornColor.rust, AcornColor.rust.opacity(0.10))
                        case .unchanged(let count): row(" ", String(localized: "⋯ \(count) unchanged lines"), AcornColor.inkTertiary, .clear)
                        }
                    }
                    if changes.lines.count > Self.shown {
                        let more = changes.lines.count - Self.shown
                        row(" ", "⋯ " + (more == 1 ? String(localized: "1 more line") : String(localized: "\(more.formatted()) more lines")), AcornColor.inkTertiary, .clear)
                    }
                }
                .fixedSize()
            }
            .frame(maxHeight: 300)
        }
        .acornClipped(radius: Radius.m)
    }

    private func row(_ sign: String, _ text: String, _ tint: Color, _ ground: Color) -> some View {
        HStack(spacing: 0) {
            Text(sign).frame(width: textScaled(16)).foregroundStyle(tint)
            Text(text.isEmpty ? " " : text).foregroundStyle(AcornColor.ink)
            Spacer(minLength: 0)
        }
        .font(.acornMono)
        .padding(.horizontal, 6).padding(.vertical, 1)
        .background(ground)
    }
}

struct PlanCard: View {
    var plan: PlanData

    var body: some View {
        let done = plan.entries.filter { $0.status == .completed }.count
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Label(String(localized: "Plan (steps)", defaultValue: "Plan"), systemImage: "list.bullet.clipboard").font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink)
                Spacer()
                Text("\(done) of \(plan.entries.count)").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).monospacedDigit()
            }
            ProgressView(value: Double(done), total: Double(max(1, plan.entries.count)))
                .tint(AcornColor.moss)
                .scaleEffect(y: 0.6)
            VStack(alignment: .leading, spacing: 6) {
                ForEach(Array(plan.entries.enumerated()), id: \.offset) { _, entry in
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        Group {
                            switch entry.status {
                            case .completed: Image(systemName: "checkmark.circle.fill").foregroundStyle(AcornColor.moss).accessibilityLabel("Done")
                            case .inProgress: Image(systemName: "circle.lefthalf.filled").foregroundStyle(AcornColor.accent).accessibilityLabel("Now")
                            case .pending: Image(systemName: "circle").foregroundStyle(AcornColor.inkTertiary).accessibilityLabel(String(localized: "Open (state)", defaultValue: "Open"))
                            }
                        }
                        .font(.system(size: 12))
                        Text(entry.content)
                            .font(.acornCallout)
                            .foregroundStyle(entry.status == .completed ? AcornColor.inkTertiary : AcornColor.ink)
                            .strikethrough(entry.status == .completed, color: AcornColor.inkTertiary)
                            .fontWeight(entry.status == .inProgress ? .semibold : .regular)
                    }
                    .accessibilityElement(children: .combine)
                }
            }
        }
        .acornCard()
    }
}
