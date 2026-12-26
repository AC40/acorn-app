import AcornKit
import SwiftUI
import Testing
import WidgetKit
@testable import AcornUI

/// The "Needs You" widget with its buttons, for review.
@Suite("Widget buttons", .serialized, .pictures)
struct WidgetApprovalPictures {
    private func request(_ id: String, _ text: String, target: String? = nil, note: String? = nil, canAnswer: Bool = true, serious: Bool = false) -> GlanceApproval {
        GlanceApproval(id: id, chatId: "b", botName: "Juniper", avatar: Avatar(colors: AcornColor.blobPalettes[1], seed: 16), text: text, isSerious: serious,
                       target: target, note: note, canAnswer: canAnswer, createdAt: Date() - 300)
    }

    private func tile(_ list: [GlanceApproval], _ f: WidgetFamily, answer: WidgetAnswer? = nil, live: Bool = true, may: Bool = true) -> some View {
        let size = SystemPictures.size(f)
        return AcornWidgetView(kind: .approvals, family: f, result: .ready(Glance(accountId: "x", approvals: list, mayApprove: may), isLive: live), answer: answer)
            .environment(\.widgetDecisionButton) { _, label in AnyView(Button {} label: { label }.buttonStyle(.plain)) }
            .padding(16).frame(width: size.width, height: size.height)
            .background { SolidPage() }.clipShape(RoundedRectangle(cornerRadius: 24))
    }

    @Test func buttons() async {
        let simple = request("1", "run a command", target: "brew upgrade")
        let medium = request("2", "add an event to your calendar", target: "Title: Dentist · Start: Fri 9:00 · Calendar: Home", note: "Has read text from others")
        let long = request("3", "run a command", target: String(repeating: "cp ~/Documents/report.pdf /Volumes/Backup/ && ", count: 3))
        let risky = request("4", "delete the folder “Old projects”", note: "Can’t be undone", canAnswer: false, serious: true)
        let done = WidgetAnswer(approvalId: "0", outcome: .allowed, text: "Allowed once"), late = WidgetAnswer(approvalId: "0", outcome: .already, text: "Already denied on Mac")
        let failed = WidgetAnswer(approvalId: "1", outcome: .failed, text: "Not answered. The server isn't answering.")
        for theme in AcornTheme.allCases {
            await Snapshot.record("widget-buttons-\(theme.rawValue)", size: CGSize(width: 740, height: 1290), look: Look(theme: theme)) {
                VStack(spacing: 18) {
                    HStack(spacing: 18) { tile([simple, medium], .systemMedium); tile([medium], .systemMedium) }
                    HStack(spacing: 18) { tile([long], .systemMedium); tile([risky], .systemMedium) }
                    HStack(spacing: 18) { tile([simple], .systemMedium, answer: done); tile([], .systemMedium, answer: late) }
                    HStack(spacing: 18) { tile([simple], .systemMedium, answer: failed); tile([simple], .systemMedium, may: false) }
                    HStack(alignment: .top, spacing: 18) { tile([simple, medium, risky, long], .systemLarge); tile([long, medium], .systemLarge, live: false) }
                }
                .padding(20).background(Color.gray.opacity(0.5))
            }
        }
    }
}
