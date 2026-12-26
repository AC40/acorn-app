import SwiftUI

/// The waiting cards of a list, with the requests of one bot in one stack.
struct ApprovalList: View {
    var approvals: [ApprovalRequest]
    var showsBot = false
    var openThread: ((ApprovalRequest) -> Void)?

    var body: some View {
        ForEach(ApprovalGroup.groups(approvals)) { group in
            Group {
                switch group {
                case .one(let a): ApprovalCard(request: a, showsBot: showsBot)
                case .stack(let list): ApprovalStackCard(requests: list, showsBot: showsBot)
                }
            }
            // A decided card fades out quickly and the cards below close
            // the gap. Sliding it the width of the page to the right
            // looked like a swipe nobody made.
            .transition(.asymmetric(insertion: .opacity, removal: .opacity.animation(.easeOut(duration: 0.12))))
            .contextMenu {
                if let openThread { Button("Open in Chat", systemImage: "bubble.left") { openThread(group.requests[0]) } }
            }
        }
    }
}

/// Several waiting requests of one bot: each on a line, one by one or all at
/// once. It says so when they do not carry the same risk.
struct ApprovalStackCard: View {
    var requests: [ApprovalRequest]
    var showsBot = false

    @Environment(AcornStore.self) private var store
    @Environment(\.approvalKeys) private var keys
    @State var model = ApprovalStackModel()

    /// Yes and no lie side by side: a thumb needs more room than a pointer.
    #if os(iOS)
    private static let target: CGFloat = 42
    #else
    private static let target: CGFloat = 28
    #endif

    var body: some View {
        let left = model.waiting(in: requests)
        let name = store.bot(requests.first?.botId)?.name ?? String(localized: "A bot")
        VStack(alignment: .leading, spacing: 10) {
            head(name, left)
            VStack(alignment: .leading, spacing: 0) {
                ForEach(Array(left.enumerated()), id: \.element.id) { i, a in
                    VStack(alignment: .leading, spacing: 0) {
                        if i > 0 { RowDivider(inset: 0) }
                        row(a)
                    }
                    .transition(.reveal)
                }
            }
            .acornSurface(AcornColor.sunken.opacity(0.5), radius: Radius.m)
            if let error = model.error { ErrorMessageView(error) }
            foot(left)
        }
        .padding(12)
        .acornSurface(stroke: AcornColor.amber.opacity(0.45), lineWidth: 1.2)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("\(left.count) requests from \(name)")
        .onChange(of: model.open) { was, now in
            if now != nil || keys.reading.wrappedValue == was { keys.reading.wrappedValue = now }
        }
        .onDisappear {
            if let open = model.open, keys.reading.wrappedValue == open { keys.reading.wrappedValue = nil }
        }
    }

    private func head(_ name: String, _ left: [ApprovalRequest]) -> some View {
        HStack(spacing: 10) {
            if showsBot, let bot = store.bot(requests.first?.botId) {
                BlobView(avatar: bot.avatar, animated: false).frame(width: 30, height: 30)
            } else {
                SymbolTile("square.stack.3d.up.fill", tint: AcornColor.amber)
            }
            VStack(alignment: .leading, spacing: 2) {
                Group {
                    if left.count == 1 { Text("\(Text(name).fontWeight(.semibold)) asks for 1 thing") } else { Text("\(Text(name).fontWeight(.semibold)) asks for \(left.count) things") }
                }
                    .font(.acornBody).foregroundStyle(AcornColor.ink).contentTransition(.numericText())
                    .accessibilityAddTraits(.isHeader)
                // The card that ends first.
                if let next = left.filter({ $0.expiresAt != nil }).min(by: { $0.expiresAt! < $1.expiresAt! }) {
                    ApprovalExpiryLabel(request: next).font(.acornMicro)
                }
            }
            Spacer(minLength: 0)
        }
    }

    private func row(_ a: ApprovalRequest) -> some View {
        let isOpen = model.open == a.id
        return VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .top, spacing: 8) {
                Button { model.toggle(a) } label: {
                    HStack(alignment: .top, spacing: 7) {
                        Image(systemName: "chevron.right").font(.system(size: 8, weight: .bold)).foregroundStyle(AcornColor.inkTertiary)
                            .rotationEffect(.degrees(isOpen ? 90 : 0)).padding(.top, 4)
                        VStack(alignment: .leading, spacing: 3) {
                            Text(a.wish.prefix(1).uppercased() + a.wish.dropFirst()).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink)
                                .fixedSize(horizontal: false, vertical: true)
                            if !isOpen {
                                if let p = a.extraPreview {
                                    ClampedPreview(text: p) { model.hiddenLines[a.id] = $0 }
                                    if let n = model.hiddenLines[a.id], n > 0 {
                                        Text(n == 1 ? "1 more line" : "\(n.formatted()) more lines").font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.accent)
                                    }
                                }
                                if !a.warnings.isEmpty || a.risk == .high { ApprovalWarnings(request: a) }
                            }
                        }
                        Spacer(minLength: 0)
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityHint(isOpen ? "Closes the details" : "Shows the details")
                if model.working.contains(a.id) {
                    ProgressView().controlSize(.small).frame(width: Self.target * 2 + 2, height: Self.target)
                } else if !isOpen, store.mayApprove {
                    HStack(spacing: 2) {
                        if model.isUnread(a) {
                            Button { model.toggle(a) } label: { Image(systemName: "eye") }
                                .buttonStyle(.acornIcon(size: Self.target))
                                .keyboardShortcut(keys.shortcut(.approve, for: a.id))
                                .help("Read all of it, then allow it")
                                .accessibilityLabel("Read all of it: \(a.wish)")
                        } else {
                            Button { decide([a], .allowOnce) } label: { Image(systemName: "checkmark").foregroundStyle(AcornColor.moss) }
                                .buttonStyle(.acornIcon(size: Self.target))
                                .keyboardShortcut(keys.shortcut(.approve, for: a.id))
                                .help(keys.hint(String(localized: "Allow once"), .approve, for: a.id))
                                .accessibilityLabel("Allow once: \(a.wish)")
                        }
                        Button { decide([a], .deny) } label: { Image(systemName: "xmark").foregroundStyle(AcornColor.rust) }
                            .buttonStyle(.acornIcon(size: Self.target))
                            .keyboardShortcut(keys.shortcut(.deny, for: a.id))
                            .help(keys.hint(String(localized: "Deny"), .deny, for: a.id))
                            .accessibilityLabel("Deny: \(a.wish)")
                    }
                }
            }
            if isOpen {
                VStack(alignment: .leading, spacing: 8) {
                    ApprovalReason(request: a)
                    ApprovalCard(embedded: a) { model.hide(a.id) }
                }
                .padding(.leading, 16)
                .transition(.reveal)
            }
        }
        .padding(.horizontal, 10).padding(.vertical, 8)
    }

    @ViewBuilder private func foot(_ left: [ApprovalRequest]) -> some View {
        let warning = model.warning(left)
        VStack(alignment: .leading, spacing: 8) {
            if let warning {
                Label(warning, systemImage: "exclamationmark.triangle.fill")
                    .font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.rust)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if !store.mayApprove {
                LimitedLine(String(localized: "This device may only chat. Answer on another one."))
            } else if left.count > 1 {
                FlowLayout(spacing: 8) {
                    if model.confirming && warning != nil {
                        Button("Yes, Allow All \(left.count)") { decide(left, .allowOnce) }.buttonStyle(.acornPrimary(small: true, danger: true))
                        Button("Back") { model.confirming = false }.buttonStyle(.acornSecondary(small: true)).keyboardShortcut(.cancelAction)
                    } else {
                        Button(warning == nil ? "Allow all \(left.count) once" : "Allow all \(left.count)…") {
                            if warning == nil { decide(left, .allowOnce) } else { model.confirming = true }
                        }
                        .buttonStyle(.acornSecondary(small: true))
                        Button("Deny All") { decide(left, .deny) }.buttonStyle(.acornSecondary(small: true, tint: AcornColor.rust))
                    }
                }
                .disabled(!model.working.isEmpty)
            }
        }
    }

    private func decide(_ list: [ApprovalRequest], _ decision: ApprovalDecision) {
        Task {
            await model.decide(list, decision, confirm: { try await store.confirmOwner(for: $0) }) { try await store.decide($0, $1, confirmed: true) }
        }
    }
}

/// The first lines of a command or a text, and how many lines do not show.
private struct ClampedPreview: View {
    var text: String
    var onHidden: (Int) -> Void
    @State private var shown: CGFloat = 0
    @State private var whole: CGFloat = 0
    private static let lines = 4

    var body: some View {
        Text(text).font(.acornMono).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.leading)
            .lineLimit(Self.lines).fixedSize(horizontal: false, vertical: true)
            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { shown = $0; tell() }
            .background(alignment: .top) {
                Text(text).font(.acornMono).multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true).hidden()
                    .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { whole = $0; tell() }
            }
    }

    private func tell() {
        guard shown > 0, whole > 0 else { return }
        onHidden(max(0, Int(((whole - shown) / (shown / CGFloat(Self.lines))).rounded())))
    }
}
