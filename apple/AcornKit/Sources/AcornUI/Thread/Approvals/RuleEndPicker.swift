import SwiftUI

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
        scope?.end = id == RuleEndChoice.always ? nil : id
        if id == RuleEndChoice.task { scope?.allBots = false }
    }
}

struct RuleEndField: View {
    var rule: ApprovalRule?
    var choices: [RuleEndChoice]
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

    private func tag(_ c: RuleEndChoice) -> String? { c.id == RuleEndChoice.always && rule?.ends == nil ? nil : c.id }
}
