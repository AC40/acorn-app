import SwiftUI

/// "Would have matched 12 requests in the last 30 days", and which ones.
struct RulePreviewLine: View {
    /// The rule as it would be saved; nil while there is none yet.
    var input: ApprovalRuleInput?
    @Environment(AcornStore.self) private var store
    @State private var preview: RulePreview?
    @State private var error: AcornError?
    @State private var open = false
    @State private var shown = Self.first
    @State private var attempt = 0
    private static let first = 5

    private struct Question: Equatable {
        var input: ApprovalRuleInput?
        var attempt: Int
    }

    var body: some View {
        if input != nil {
            VStack(alignment: .leading, spacing: 6) {
                if let error {
                    HStack(spacing: 6) {
                        note(error.message)
                        Button("Try Again") { attempt += 1 }.buttonStyle(.acornLink)
                    }
                } else if let preview {
                    if preview.requests.isEmpty { note(preview.headline) } else { toggle(preview) }
                    if let gaps = preview.gaps { note(gaps) }
                    if open, !preview.requests.isEmpty { list(preview).transition(.reveal) }
                } else {
                    note(String(localized: "Checking past requests…"))
                }
            }
            .task(id: Question(input: input, attempt: attempt)) { await load() }
        }
    }

    private func note(_ text: String) -> some View {
        Text(text).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
    }

    private func toggle(_ p: RulePreview) -> some View {
        Button { Motion.toggle(opening: !open) { open.toggle() } } label: {
            HStack(spacing: 5) {
                Text(p.headline).font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.ink).multilineTextAlignment(.leading)
                Image(systemName: "chevron.right").font(.system(size: 8, weight: .bold)).foregroundStyle(AcornColor.inkTertiary)
                    .rotationEffect(.degrees(open ? 90 : 0))
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityHint(open ? "Hide the requests" : "Show the requests")
        .accessibilityIdentifier("rule.preview")
    }

    private func list(_ p: RulePreview) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(Array(p.requests.prefix(shown).enumerated()), id: \.element.id) { i, r in
                if i > 0 { RowDivider(inset: 10) }
                row(r)
            }
            if p.requests.count > shown {
                RowDivider(inset: 10)
                FoldRow(title: String(localized: "Show \(p.requests.count - shown) More"), inset: 10) { Motion.toggle(opening: true) { shown = p.requests.count } }
            } else if p.matched > p.requests.count {
                RowDivider(inset: 10)
                note(String(localized: "Only the newest \(p.requests.count) are shown.")).padding(10)
            }
        }
        .acornSurface(AcornColor.sunken.opacity(0.6), radius: Radius.m)
    }

    private func row(_ r: PastRequest) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(ToolTitle.shortPath(r.what)).font(r.isCommand ? .acornMono : .acornCaption).foregroundStyle(AcornColor.ink)
                .lineLimit(2).truncationMode(.middle)
            Text(meta(r)).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary).lineLimit(1)
        }
        .padding(.horizontal, 10).padding(.vertical, 7)
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .combine)
    }

    private func meta(_ r: PastRequest) -> String {
        let who = input?.botId == nil ? store.bot(r.botId)?.name : nil
        return ([who].compactMap { $0 } + [r.at.formatted(.dateTime.day().month(.abbreviated).hour().minute()), r.outcome]).joined(separator: " · ")
    }

    private func load() async {
        guard let input else { return }
        // The first answer at once; then wait until the typing stops.
        if preview != nil || error != nil {
            try? await Task.sleep(for: .milliseconds(350))
            if Task.isCancelled { return }
        }
        do {
            let new = try await store.api.previewRule(input)
            if Task.isCancelled { return }
            withAnimation(Motion.standard) { preview = new; error = nil; shown = Self.first }
        } catch {
            if Task.isCancelled { return }
            self.error = AcornError.from(error)
        }
    }
}

extension RuleScope {
    /// The rule this choice makes, to ask what it would have matched.
    func previewInput(_ choices: [RuleChoice], bot: String, action: RuleAction = .allow) -> ApprovalRuleInput? {
        guard let c = choices.first(where: { $0.id == choice }) else { return nil }
        return ApprovalRuleInput(botId: allBots ? nil : bot, match: c.match, action: action, description: "")
    }
}
