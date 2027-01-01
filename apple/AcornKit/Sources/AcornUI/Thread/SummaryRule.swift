import SwiftUI
import AcornKit

struct SummaryRule: View {
    var symbol: String
    var tint = AcornColor.accent
    var label: String
    var isWorking = false
    var summary: String?
    @State private var expanded = false

    private var shownSummary: String? {
        summary.flatMap { $0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? nil : $0 }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            LabeledRule {
                Group {
                    if shownSummary != nil {
                        Button { Motion.toggle(opening: !expanded) { expanded.toggle() } } label: { words.contentShape(Rectangle()) }
                            .buttonStyle(.plain)
                            .accessibilityHint(expanded ? "Hides the summary" : "Shows the summary")
                    } else {
                        words
                            .accessibilityElement(children: .combine)
                            .accessibilityAddTraits(.isStaticText)
                    }
                }
                .layoutPriority(1)
            }
            if expanded, let shownSummary {
                MarkdownView(shownSummary, size: .callout, color: AcornColor.inkSecondary)
                    .padding(.leading, ThreadMetrics.contentInset)
                    .transition(.reveal)
            }
        }
        .padding(.vertical, 8)
    }

    private var words: some View {
        HStack(spacing: 6) {
            if isWorking {
                ProgressView().controlSize(.mini)
            } else {
                Image(systemName: symbol).font(.system(size: 10, weight: .semibold)).foregroundStyle(tint)
            }
            Text(label).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.center)
            if shownSummary != nil {
                Image(systemName: "chevron.down").font(.system(size: 8, weight: .bold)).foregroundStyle(AcornColor.inkTertiary)
                    .rotationEffect(.degrees(expanded ? 180 : 0))
            }
        }
        .fixedSize(horizontal: false, vertical: true)
    }
}
