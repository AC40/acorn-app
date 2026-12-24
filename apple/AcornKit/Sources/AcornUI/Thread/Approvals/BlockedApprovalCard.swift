import SwiftUI

/// The safety check stopped an action. The bot went on without it; the user
/// can allow it after all.
struct BlockedApprovalCard: View {
    var request: ApprovalRequest
    var bot: String
    var showsBot = false
    @State private var shows = false

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .top, spacing: 10) {
                SymbolTile("xmark.shield.fill", tint: AcornColor.rust)
                VStack(alignment: .leading, spacing: 3) {
                    Text("The safety check did not let \(Text(bot).fontWeight(.semibold)) \(request.wish)")
                        .font(.acornBody).foregroundStyle(AcornColor.ink).fixedSize(horizontal: false, vertical: true)
                        .accessibilityAddTraits(.isHeader)
                    if let why = request.review?.reason, !why.isEmpty {
                        Text(why).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                            .textSelection(.enabled)
                    }
                    if !request.outside.isEmpty {
                        Text("It had read text from others: \(OutsideText.list(request.outside)).")
                            .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).fixedSize(horizontal: false, vertical: true)
                            .help(request.outside.joined(separator: "\n"))
                    }
                }
                .frame(maxWidth: .infinity, minHeight: 28, alignment: .leading)
            }
            if shows, let preview = request.extraPreview {
                CodeBlockView(code: request.isCommand ? preview : ToolTitle.shortPath(preview), language: request.isCommand ? "sh" : nil,
                              label: ApprovalCard.previewLabel(request), maxHeight: 220, wraps: true)
                    .transition(.reveal)
            }
            FlowLayout(spacing: 8) {
                if request.extraPreview != nil {
                    Button(shows ? "Hide details" : "Show what it was") { Motion.toggle(opening: !shows) { shows.toggle() } }
                        .buttonStyle(.acornSecondary(small: true))
                }
                OverruleButton(requestId: request.id, bot: bot)
            }
        }
        .padding(12)
        .acornSurface(stroke: AcornColor.rust.opacity(0.35), lineWidth: 1.2)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Stopped by the safety check")
    }
}

/// "Allow anyway", with a question before: the check had a reason.
struct OverruleButton: View {
    var requestId: String
    var bot: String
    var done: () -> Void = {}
    @Environment(AcornStore.self) private var store
    @State private var confirms = false
    @State private var busy = false
    @State private var error: AcornError?

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Button { confirms = true } label: {
                HStack(spacing: 5) {
                    if busy { ProgressView().controlSize(.mini) }
                    Text("Allow anyway")
                }
            }
            .buttonStyle(.acornSecondary(small: true, tint: AcornColor.rust))
            .disabled(busy)
            .accessibilityIdentifier("approval.overrule")
            .confirmationDialog("Allow it anyway?", isPresented: $confirms, titleVisibility: .visible) {
                Button("Allow Once") { overrule() }
            } message: {
                Text("\(bot) hears about it and may do exactly this one time in the next 30 minutes.")
            }
            if let error { ErrorMessageView(error) }
        }
    }

    private func overrule() {
        busy = true
        error = nil
        Task {
            do {
                try await store.overrule(requestId)
                Haptics.success()
                done()
            } catch {
                self.error = AcornError.from(error)
                Haptics.error()
            }
            busy = false
        }
    }
}
