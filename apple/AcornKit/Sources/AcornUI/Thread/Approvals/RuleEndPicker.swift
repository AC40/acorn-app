import SwiftUI

/// "Duration" for a rule on a card. Nothing with a server whose rules have no end.
struct RuleEndPicker: View {
    var choices: [RuleEndChoice]
    @Binding var scope: RuleScope?

    var body: some View {
        if !choices.isEmpty {
            HStack(spacing: 8) {
                Text("Duration").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).accessibilityHidden(true)
                PopUpPicker(String(localized: "Duration"), selection: Binding(get: { scope?.end ?? RuleEndChoice.always }, set: { choose($0) })) {
                    ForEach(choices) { Text($0.title).tag($0.id) }
                }
                .labelsHidden().fixedSize()
                .accessibilityLabel("Rule duration")
            }
        }
    }

    private func choose(_ id: String) {
        // "Always" is a rule without an end: then none goes out.
        scope?.end = id == RuleEndChoice.always ? nil : id
        // The work is of one bot.
        if id == RuleEndChoice.task { scope?.allBots = false }
    }
}

/// The end of a rule in the rule editor: as it is, or a new one from now.
struct RuleEndField: View {
    var rule: ApprovalRule?
    var choices: [RuleEndChoice]
    /// nil: leave it as it is.
    @Binding var end: String?

    var body: some View {
        if !choices.isEmpty {
            Section {
                PopUpPicker(String(localized: "Duration"), selection: $end) {
                    if let text = rule?.endText() { Text(text).tag(String?.none) }
                    ForEach(choices) { Text($0.title).tag(tag($0)) }
                }
            } footer: {
                if rule?.hasEnded() == true, end == nil {
                    Text("This rule has expired. Choose a new duration to reactivate it.")
                }
            }
        }
    }

    /// "Always" is how a rule without an end is already.
    private func tag(_ c: RuleEndChoice) -> String? { c.id == RuleEndChoice.always && rule?.ends == nil ? nil : c.id }
}
