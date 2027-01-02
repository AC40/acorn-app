import SwiftUI

struct TaskApprovals: View {
    var approvals: [ApprovalRequest]
    var maxHeight: CGFloat
    @Environment(AcornStore.self) private var store
    @Environment(\.approvalKeys) private var keys
    @State private var showsAll = false
    @State private var height: CGFloat = 0

    var body: some View {
        let shown = Self.shown(approvals, last: keys.shownTask)
        let more = approvals.count - 1
        VStack(spacing: 6) {
            if let shown {
                ScrollView {
                    VStack(spacing: 8) {
                        ForEach(showsAll ? [shown] + approvals.filter { $0.id != shown.id } : [shown]) { a in
                            if let task = store.task(threadId: a.threadId) {
                                ApprovalCard(request: a, from: task)
                                    .transition(.asymmetric(insertion: .opacity, removal: .opacity.animation(.easeOut(duration: 0.12))))
                            }
                        }
                    }
                    .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { height = $0 }
                }
                .scrollBounceBehavior(.basedOnSize)
                .frame(height: min(height, maxHeight))
                .clipShape(RoundedRectangle(cornerRadius: Radius.card, style: .continuous))
            }
            if more > 0 {
                Button { Motion.toggle(opening: !showsAll) { showsAll.toggle() } } label: {
                    Group {
                        if showsAll { Text("Show Less") } else if more == 1 { Text("+ 1 more request from tasks of this chat") } else { Text("+ \(approvals.count - 1) more requests from tasks of this chat") }
                    }
                }
                .buttonStyle(.acornLink(.acornCaption, tint: AcornColor.inkSecondary))
                .accessibilityIdentifier("tasks.approvals.more")
            }
        }
        .onChange(of: more < 1) { _, none in if none { showsAll = false } }
    }

    static func shown(_ newestFirst: [ApprovalRequest], last: String?) -> ApprovalRequest? {
        newestFirst.first { $0.id == last } ?? newestFirst.first
    }
}

struct ApprovalTaskLine: View {
    var task: BotTask
    var request: ApprovalRequest
    @Environment(AppModel.self) private var app: AppModel?

    var body: some View {
        HStack(spacing: 8) {
            Text("From task \(Text(task.title).fontWeight(.semibold).foregroundStyle(AcornColor.ink))")
                .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1).truncationMode(.tail)
            Spacer(minLength: 8)
            Button { app?.open(approval: request) } label: {
                HStack(spacing: 4) {
                    Text("Open Task")
                    Image(systemName: "chevron.right").font(.system(size: 8, weight: .bold))
                }
            }
            .buttonStyle(.acornLink(.acornCaption))
            .layoutPriority(1)
            .accessibilityLabel("Open the task \(task.title)")
        }
    }
}
