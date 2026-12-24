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

/// A run of tool calls as one card with compact, expandable rows. With the
/// "One line" setting it is a single quiet line until the user opens it.
struct WorkGroupView: View {
    var items: [Item]
    var bot: Bot
    @State private var collapsed: Bool?
    @AppStorage(ThreadDisplay.key) private var display = ThreadDisplay()

    private var tools: [Item] { items.filter { $0.kind == .toolCall } }
    private var isRunning: Bool { tools.contains { if case .toolCall(let t) = $0.payload { return t.status == .inProgress || t.status == .pending } ; return false } }
    private var asLine: Bool { display.toolCalls == .line }
    private var defaultCollapsed: Bool { asLine || (tools.count > 4 && !isRunning) }
    private var hasHeader: Bool { asLine || tools.count > 1 }

    var body: some View {
        let isCollapsed = hasHeader && (collapsed ?? defaultCollapsed)
        if asLine && isCollapsed {
            // No card: the line weighs as little as the summary under an answer.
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
                // From the one-line summary, the card is uncovered in place.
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
                // One block, uncovered in place as the card grows.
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
        .acornSurface()
        .environment(\.workBotId, bot.id)
    }

    var summary: String {
        let failed = tools.filter { if case .toolCall(let t) = $0.payload { return t.hasFailed }; return false }.count
        let n = tools.count
        var s = isRunning ? "Working · \(n) step\(n == 1 ? "" : "s")" : "Used \(n) tool\(n == 1 ? "" : "s")"
        if failed > 0 { s += " · \(failed) failed" }
        return s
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
                    if let diff = call.diff { DiffStat(diff: diff) }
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
            .animation(Motion.gentle(Motion.quick), value: call.canStop)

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
        return shown.isEmpty ? call.kind.rawValue.capitalized : shown
    }

    var subtitle: String? {
        if let agent = call.agent { return agent.line }
        if call.wasStopped { return "Stopped" }
        if let where_ = ToolTitle.display(title: call.title, server: call.server, tool: call.tool).subtitle { return where_ }
        if let loc = call.locations.first { return ToolTitle.shortPath(loc.path) + (loc.line.map { ":\($0)" } ?? "") }
        return nil
    }
}

struct DiffStat: View {
    var diff: FileDiff
    var body: some View {
        let (add, del) = LineDiff.counts(old: diff.oldText ?? "", new: diff.newText)
        HStack(spacing: 4) {
            Text("+\(add)").foregroundStyle(AcornColor.moss)
            Text("−\(del)").foregroundStyle(AcornColor.rust)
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
                labeled("Input") {
                    if let cmd = input["command"]?.stringValue ?? input["cmd"]?.stringValue {
                        CodeBlockView(code: cmd, language: "sh", maxHeight: 200)
                    } else {
                        CodeBlockView(code: input.prettyJSON, language: "json", maxHeight: 220)
                    }
                }
            }
            if let output = call.output, !output.isEmpty {
                labeled(call.status == .failed ? "Error" : "Output") {
                    let shown = ToolOutput.unfenced(output)
                    CodeBlockView(code: shown.code, language: shown.language, maxHeight: 260)
                }
            }
            if !call.locations.isEmpty, call.locations.count > 1 || call.diff == nil {
                labeled(call.locations.count == 1 ? "File" : "Files") {
                    VStack(alignment: .leading, spacing: 3) {
                        ForEach(call.locations, id: \.self) { loc in
                            FilePathLabel(path: loc.path, line: loc.line)
                        }
                    }
                }
            }
        }
    }

    func labeled<C: View>(_ title: String, @ViewBuilder _ content: () -> C) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(title).acornSectionLabel()
            content()
        }
    }
}

/// A unified diff of one file.
struct DiffView: View {
    var diff: FileDiff

    var body: some View {
        let lines = LineDiff.diff(old: diff.oldText ?? "", new: diff.newText)
        VStack(alignment: .leading, spacing: 0) {
            HStack {
                Image(systemName: "doc.text").font(.system(size: 10))
                FilePathLabel(path: diff.path, font: .acornMicro)
                Spacer()
                DiffStat(diff: diff)
            }
            .foregroundStyle(AcornColor.inkSecondary)
            .padding(.horizontal, 10).padding(.vertical, 6)
            .background(AcornColor.sunken)
            ScrollView([.horizontal, .vertical]) {
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(Array(lines.prefix(400).enumerated()), id: \.offset) { _, line in
                        HStack(spacing: 0) {
                            Text(line.kind == .added ? "+" : line.kind == .removed ? "−" : " ")
                                .frame(width: textScaled(16))
                                .foregroundStyle(line.kind == .added ? AcornColor.moss : line.kind == .removed ? AcornColor.rust : AcornColor.inkTertiary)
                            Text(line.text.isEmpty ? " " : line.text).foregroundStyle(AcornColor.ink)
                            Spacer(minLength: 0)
                        }
                        .font(.acornMono)
                        .padding(.horizontal, 6).padding(.vertical, 1)
                        .background(line.kind == .added ? AcornColor.moss.opacity(0.12) : line.kind == .removed ? AcornColor.rust.opacity(0.10) : .clear)
                    }
                }
                .fixedSize()
            }
            .frame(maxHeight: 300)
        }
        .acornClipped(radius: Radius.m)
    }
}

/// A small LCS line diff, good enough for tool call previews.
enum LineDiff {
    enum Kind { case same, added, removed }
    struct Line { var kind: Kind; var text: String }

    static func counts(old: String, new: String) -> (Int, Int) {
        let d = diff(old: old, new: new)
        return (d.filter { $0.kind == .added }.count, d.filter { $0.kind == .removed }.count)
    }

    static func diff(old: String, new: String) -> [Line] {
        let a = old.isEmpty ? [] : old.components(separatedBy: "\n")
        let b = new.components(separatedBy: "\n")
        if a.count * b.count > 400_000 {
            return a.map { Line(kind: .removed, text: $0) } + b.map { Line(kind: .added, text: $0) }
        }
        var lcs = Array(repeating: Array(repeating: 0, count: b.count + 1), count: a.count + 1)
        if !a.isEmpty && !b.isEmpty {
            for i in stride(from: a.count - 1, through: 0, by: -1) {
                for j in stride(from: b.count - 1, through: 0, by: -1) {
                    lcs[i][j] = a[i] == b[j] ? lcs[i + 1][j + 1] + 1 : max(lcs[i + 1][j], lcs[i][j + 1])
                }
            }
        }
        var out: [Line] = []
        var i = 0, j = 0
        while i < a.count && j < b.count {
            if a[i] == b[j] { out.append(Line(kind: .same, text: a[i])); i += 1; j += 1 }
            else if lcs[i + 1][j] >= lcs[i][j + 1] { out.append(Line(kind: .removed, text: a[i])); i += 1 }
            else { out.append(Line(kind: .added, text: b[j])); j += 1 }
        }
        while i < a.count { out.append(Line(kind: .removed, text: a[i])); i += 1 }
        while j < b.count { out.append(Line(kind: .added, text: b[j])); j += 1 }
        // Trim long unchanged stretches to 3 lines of context.
        var trimmed: [Line] = []
        var k = 0
        while k < out.count {
            if out[k].kind == .same {
                var e = k
                while e < out.count && out[e].kind == .same { e += 1 }
                let run = e - k
                if run > 7 {
                    let headKeep = k == 0 ? 0 : 3, tailKeep = e == out.count ? 0 : 3
                    trimmed += out[k..<(k + headKeep)]
                    trimmed.append(Line(kind: .same, text: "⋯ \(run - headKeep - tailKeep) unchanged lines"))
                    trimmed += out[(e - tailKeep)..<e]
                } else {
                    trimmed += out[k..<e]
                }
                k = e
            } else {
                trimmed.append(out[k])
                k += 1
            }
        }
        return trimmed
    }
}

// MARK: - Plan

struct PlanCard: View {
    var plan: PlanData

    var body: some View {
        let done = plan.entries.filter { $0.status == .completed }.count
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Label("Plan", systemImage: "list.bullet.clipboard").font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink)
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
                            case .pending: Image(systemName: "circle").foregroundStyle(AcornColor.inkTertiary).accessibilityLabel("Open")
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
