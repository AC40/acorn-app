import SwiftUI

/// One quiet line on a card: the user allowed this again and again.
struct RuleSuggestionLine: View {
    var request: ApprovalRequest
    /// Opens "Always Allow" on the card, which shows the rule before it is made.
    var makeRule: () -> Void
    @Environment(AcornStore.self) private var store
    @State private var error: AcornError?

    var body: some View {
        if let s = request.suggestion, !request.ruleChoices.isEmpty, !store.declinedSuggestions.contains(s.id) {
            FlowLayout(spacing: 10) {
                Text("You allowed this \(s.count) times in \(s.days) days.").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                Button("Create Rule…", action: makeRule).buttonStyle(.acornLink)
                    .help("Choose what this bot may do without asking")
                Button("Keep Asking") { decline(s) }.buttonStyle(.acornLink(tint: AcornColor.inkSecondary))
                    .help("Acorn won't suggest this rule again")
            }
            .transition(.reveal)
            if let error { ErrorMessageView(error) }
        }
    }

    private func decline(_ s: RuleSuggestion) {
        error = nil
        Task {
            do { try await store.answer(suggestion: s.id, accept: false) } catch { self.error = AcornError.from(error) }
        }
    }
}

/// Settings › Approvals: rules Acorn suggests. Nothing while there are none.
struct RuleSuggestionsGroup: View {
    @Environment(AcornStore.self) private var store
    @State private var suggestions: [RuleSuggestion] = []
    @State private var busy: String?
    @State private var error: AcornError?

    var body: some View {
        // The group itself, and not nothing, so that the task below runs.
        VStack(alignment: .leading, spacing: 0) {
            if !suggestions.isEmpty {
                SettingsGroup(String(localized: "Suggested rules"), footer: String(localized: "Approved 5+ times in 30 days with no denials. Acorn never creates rules automatically.")) {
                    ForEach(Array(suggestions.enumerated()), id: \.element.id) { i, s in
                        if i > 0 { RowDivider(inset: 12) }
                        row(s)
                    }
                    if let error { ErrorMessageView(error).groupRow(vertical: 12) }
                }
                .padding(.bottom, 22)
                .transition(.reveal)
            }
        }
        .task {
            // Only an offer: without it nothing is missing.
            if let list = try? await store.api.ruleSuggestions() { withAnimation(Motion.standard) { suggestions = list } }
        }
    }

    private func row(_ s: RuleSuggestion) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            VStack(alignment: .leading, spacing: 2) {
                Text(s.description).font(.acornCallout).foregroundStyle(AcornColor.ink).lineLimit(2).truncationMode(.middle)
                Text("\(store.bot(s.botId)?.name ?? String(localized: "A bot")) · you allowed it \(s.count) times").font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
            }
            .accessibilityElement(children: .combine)
            FlowLayout(spacing: 8) {
                Button("Add Rule") { answer(s, true) }.buttonStyle(.acornSecondary(small: true))
                    .accessibilityLabel("Add the rule \(s.description)")
                Button("Keep Asking") { answer(s, false) }.buttonStyle(.acornSecondary(small: true, tint: AcornColor.inkSecondary))
                    .accessibilityLabel("No rule for \(s.description)")
            }
            .disabled(busy == s.id)
        }
        .groupRow(vertical: 12)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func answer(_ s: RuleSuggestion, _ accept: Bool) {
        busy = s.id
        error = nil
        Task {
            do {
                try await store.answer(suggestion: s.id, accept: accept)
                if accept { Haptics.success() }
                Motion.toggle(opening: false) { suggestions.removeAll { $0.id == s.id } }
            } catch { self.error = AcornError.from(error) }
            busy = nil
        }
    }
}
