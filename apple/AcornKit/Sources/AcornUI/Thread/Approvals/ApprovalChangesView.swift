import SwiftUI

/// What a request changes on a bot, a group, a routine or a page: each field
/// before and after. Long texts show only the lines around a change.
struct ApprovalChangesView: View {
    var changes: [ApprovalChange]
    @State private var showsAll = false

    /// Lines shown before "Show All".
    private static let shown = 24

    private struct Field: Identifiable {
        var id: String
        var change: ApprovalChange
        /// nil: short, on one line.
        var lines: [TextDiff.Line]?
    }

    private let fields: [Field]

    init(changes: [ApprovalChange]) {
        self.changes = changes
        fields = changes.enumerated().map { i, c in
            let short = max(c.before.count, c.after.count) <= 60 && !c.before.contains("\n") && !c.after.contains("\n")
            return Field(id: "\(i)-\(c.label)", change: c, lines: short ? nil : TextDiff.lines(c.before, c.after))
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(Array(fields.enumerated()), id: \.element.id) { i, f in
                if i > 0 { RowDivider(inset: 0) }
                VStack(alignment: .leading, spacing: 5) {
                    Text(f.change.label).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
                    if let lines = f.lines { diff(lines, isNew: f.change.before.isEmpty) } else { short(f.change) }
                }
                .padding(.horizontal, 10).padding(.vertical, 8)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .acornSurface(AcornColor.sunken.opacity(0.6), radius: Radius.m)
    }

    private func short(_ c: ApprovalChange) -> some View {
        FlowLayout(spacing: 6) {
            if !c.before.isEmpty {
                Text(c.before).strikethrough(color: AcornColor.rust.opacity(0.7)).foregroundStyle(AcornColor.inkSecondary)
                Image(systemName: "arrow.right").font(.system(size: 10, weight: .semibold)).foregroundStyle(AcornColor.inkTertiary)
            }
            Text(c.after.isEmpty ? "(empty)" : c.after).fontWeight(.medium).foregroundStyle(c.after.isEmpty ? AcornColor.inkTertiary : AcornColor.ink)
        }
        .font(.acornCallout)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(c.before.isEmpty ? "\(c.label): \(c.after)" : "\(c.label): was \(c.before), becomes \(c.after.isEmpty ? String(localized: "empty") : c.after)")
    }

    @ViewBuilder private func diff(_ lines: [TextDiff.Line], isNew: Bool) -> some View {
        let part = showsAll ? lines : Array(lines.prefix(Self.shown))
        LazyVStack(alignment: .leading, spacing: 0) {
            ForEach(Array(part.enumerated()), id: \.offset) { _, l in row(l, isNew: isNew) }
        }
        .textSelection(.enabled)
        if lines.count > Self.shown {
            Button(showsAll ? "Show Less" : "Show All \(lines.count) Lines") { Motion.toggle(opening: !showsAll) { showsAll.toggle() } }
                .buttonStyle(.acornLink)
        }
    }

    @ViewBuilder private func row(_ l: TextDiff.Line, isNew: Bool) -> some View {
        switch l {
        case .same(let s): line(" ", s, AcornColor.inkSecondary, nil, "")
        case .removed(let s): line("−", s, AcornColor.ink, AcornColor.rust, String(localized: "Removed:") + " ")
        // A new text is all "added": the colour would say nothing.
        case .added(let s): line(isNew ? " " : "+", s, AcornColor.ink, isNew ? nil : AcornColor.moss, isNew ? "" : String(localized: "Added:") + " ")
        case .gap(let n):
            Text(n == 1 ? "1 line without changes" : "\(n) lines without changes").font(.acornMicro).foregroundStyle(AcornColor.inkTertiary).padding(.vertical, 3).padding(.leading, 16)
        }
    }

    private func line(_ sign: String, _ s: String, _ color: Color, _ tint: Color?, _ spoken: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 5) {
            Text(sign).font(.acornMono).foregroundStyle(tint ?? .clear).frame(width: 11).accessibilityHidden(true)
            Text(s.isEmpty ? " " : s).font(.acornCallout).foregroundStyle(color).fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
                .accessibilityLabel(spoken + s)
        }
        .padding(.vertical, 1)
        .background((tint ?? .clear).opacity(0.10))
    }
}
