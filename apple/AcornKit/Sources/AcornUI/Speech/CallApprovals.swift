import AcornKit
import SwiftUI

/// The requests of this chat and of the bot's background tasks, over the call. The bot reads out what
/// can be decided by voice; everything can be decided here.
public struct CallApprovals: View {
    private let store: AcornStore
    private let bot: Bot
    @State private var height: CGFloat = 0

    public init(store: AcornStore, bot: Bot) {
        self.store = store
        self.bot = bot
    }

    /// The same ones that the voice reads out.
    private var waiting: [ApprovalRequest] {
        store.pendingApprovals(for: bot.id).filter { r in r.threadId == bot.threadId || store.tasks.contains { $0.threadId == r.threadId } }
    }

    public var body: some View {
        let waiting = waiting
        ZStack {
            if !waiting.isEmpty {
                ScrollView {
                    VStack(alignment: .leading, spacing: 10) {
                        ApprovalList(approvals: waiting)
                    }
                    .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { height = $0 }
                }
                .scrollBounceBehavior(.basedOnSize)
                .frame(maxWidth: 520, maxHeight: max(height, 60))
                .transition(.opacity)
                .accessibilityElement(children: .contain)
                .accessibilityLabel("Waiting for your decision")
                .accessibilityIdentifier("voice.approvals")
                .approvalKeys(for: waiting)
            }
        }
        .animation(Motion.standard, value: waiting.map(\.id))
        .environment(store)
        .acornThemed()
    }
}
