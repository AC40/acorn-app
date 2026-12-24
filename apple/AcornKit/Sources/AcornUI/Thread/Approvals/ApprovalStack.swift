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
    @AppStorage(CustomShortcuts.key) private var keys = CustomShortcuts()
    @State private var open: String?
    @State private var gone: Set<String> = []
    @State private var working: Set<String> = []
    @State private var confirming = false
    @State private var error: AcornError?
    /// Lines of a preview that do not fit in its row, and the requests whose
    /// whole text was on screen.
    @State private var hiddenLines: [String: Int] = [:]
    @State private var seen: Set<String> = []

    /// Yes and no lie side by side: a thumb needs more room than a pointer.
    #if os(iOS)
    private static let target: CGFloat = 42
    #else
    private static let target: CGFloat = 28
    #endif

    var body: some View {
        // The oldest first, in the thread and in the Inbox alike.
        let left = requests.filter { !gone.contains($0.id) && $0.state == .pending }.sorted { ($0.createdAt, $0.id) < ($1.createdAt, $1.id) }
        let name = store.bot(requests.first?.botId)?.name ?? "A bot"
        VStack(alignment: .leading, spacing: 10) {
            head(name, left)
            VStack(alignment: .leading, spacing: 0) {
                ForEach(Array(left.enumerated()), id: \.element.id) { i, a in
                    VStack(alignment: .leading, spacing: 0) {
                        if i > 0 { RowDivider(inset: 0) }
                        row(a, first: i == 0)
                    }
                    .transition(.reveal)
                }
            }
            .acornSurface(AcornColor.sunken.opacity(0.5), radius: Radius.m)
            if let error { ErrorMessageView(error) }
            foot(left)
        }
        .padding(12)
        .acornSurface(stroke: AcornColor.amber.opacity(0.45), lineWidth: 1.2)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("\(left.count) requests from \(name)")
    }

    private func head(_ name: String, _ left: [ApprovalRequest]) -> some View {
        HStack(spacing: 10) {
            if showsBot, let bot = store.bot(requests.first?.botId) {
                BlobView(avatar: bot.avatar, animated: false).frame(width: 30, height: 30)
            } else {
                SymbolTile("square.stack.3d.up.fill", tint: AcornColor.amber)
            }
            VStack(alignment: .leading, spacing: 2) {
                Text("\(Text(name).fontWeight(.semibold)) asks for \(left.count) \(left.count == 1 ? "thing" : "things")")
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

    private func row(_ a: ApprovalRequest, first: Bool) -> some View {
        let isOpen = open == a.id
        return VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .top, spacing: 8) {
                Button { toggle(a) } label: {
                    HStack(alignment: .top, spacing: 7) {
                        Image(systemName: "chevron.right").font(.system(size: 8, weight: .bold)).foregroundStyle(AcornColor.inkTertiary)
                            .rotationEffect(.degrees(isOpen ? 90 : 0)).padding(.top, 4)
                        VStack(alignment: .leading, spacing: 3) {
                            Text(a.wish.prefix(1).uppercased() + a.wish.dropFirst()).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink)
                                .fixedSize(horizontal: false, vertical: true)
                            if !isOpen {
                                if let p = a.extraPreview {
                                    ClampedPreview(text: p) { hiddenLines[a.id] = $0 }
                                    if let n = hiddenLines[a.id], n > 0 {
                                        Text("\(n.formatted()) more \(n == 1 ? "line" : "lines")").font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.accent)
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
                if working.contains(a.id) {
                    ProgressView().controlSize(.small).frame(width: Self.target * 2 + 2, height: Self.target)
                } else if !isOpen {
                    HStack(spacing: 2) {
                        if isUnread(a) {
                            // Nobody allows what they could not read.
                            Button { toggle(a) } label: { Image(systemName: "eye") }
                                .buttonStyle(.acornIcon(size: Self.target))
                                .keyboardShortcut(first ? keys.combo(for: .approve)?.keyboardShortcut : nil)
                                .help("Read all of it, then allow it")
                                .accessibilityLabel("Read all of it: \(a.wish)")
                        } else {
                            Button { decide([a], .allowOnce) } label: { Image(systemName: "checkmark").foregroundStyle(AcornColor.moss) }
                                .buttonStyle(.acornIcon(size: Self.target))
                                .keyboardShortcut(first ? keys.combo(for: .approve)?.keyboardShortcut : nil)
                                .help(first ? hint("Allow once", .approve) : "Allow once")
                                .accessibilityLabel("Allow once: \(a.wish)")
                        }
                        Button { decide([a], .deny) } label: { Image(systemName: "xmark").foregroundStyle(AcornColor.rust) }
                            .buttonStyle(.acornIcon(size: Self.target))
                            .keyboardShortcut(first ? keys.combo(for: .deny)?.keyboardShortcut : nil)
                            .help(first ? hint("Deny", .deny) : "Deny")
                            .accessibilityLabel("Deny: \(a.wish)")
                    }
                }
            }
            if isOpen {
                VStack(alignment: .leading, spacing: 8) {
                    ApprovalReason(request: a)
                    ApprovalCard(embedded: a) { hide([a.id]) }
                }
                .padding(.leading, 16)
                .transition(.reveal)
            }
        }
        .padding(.horizontal, 10).padding(.vertical, 8)
    }

    private func isUnread(_ a: ApprovalRequest) -> Bool { (hiddenLines[a.id] ?? 0) > 0 && !seen.contains(a.id) }

    private func toggle(_ a: ApprovalRequest) {
        let opening = open != a.id
        Motion.toggle(opening: opening) { open = opening ? a.id : nil }
        if opening { seen.insert(a.id) }
    }

    private func hint(_ text: String, _ action: AppAction) -> String { keys.combo(for: action).map { "\(text) (\($0.display))" } ?? text }

    @ViewBuilder private func foot(_ left: [ApprovalRequest]) -> some View {
        let unread = left.count(where: isUnread)
        let mix = [ApprovalMix.warning(left), unread == 0 ? nil : "You have not read all of \(unread == 1 ? "one request" : "\(unread) requests")."]
            .compactMap { $0 }.joined(separator: " ").nonEmpty
        VStack(alignment: .leading, spacing: 8) {
            if let mix {
                Label(mix, systemImage: "exclamationmark.triangle.fill")
                    .font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.rust)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if left.count > 1 {
                FlowLayout(spacing: 8) {
                    if confirming && mix != nil {
                        Button("Yes, Allow All \(left.count)") { decide(left, .allowOnce) }.buttonStyle(.acornPrimary(small: true, danger: true))
                        Button("Back") { confirming = false }.buttonStyle(.acornSecondary(small: true)).keyboardShortcut(.cancelAction)
                    } else {
                        Button(mix == nil ? "Allow all \(left.count) once" : "Allow all \(left.count)…") {
                            if mix == nil { decide(left, .allowOnce) } else { confirming = true }
                        }
                        .buttonStyle(.acornSecondary(small: true))
                        Button("Deny All") { decide(left, .deny) }.buttonStyle(.acornSecondary(small: true, tint: AcornColor.rust))
                    }
                }
                .disabled(!working.isEmpty)
            }
        }
    }

    private func hide(_ ids: [String]) { Motion.toggle(opening: false) { gone.formUnion(ids); if let o = open, ids.contains(o) { open = nil } } }

    /// Only the requests the user saw: one that arrives meanwhile stays.
    private func decide(_ list: [ApprovalRequest], _ decision: ApprovalDecision) {
        let list = list.filter { !working.contains($0.id) }
        working.formUnion(list.map(\.id))
        error = nil
        confirming = false
        Task {
            var failed: AcornError?
            // One after the other: the bot gets the answers in the order it asked.
            for a in list {
                do {
                    try await store.decide(a, decision)
                    hide([a.id])
                } catch {
                    let e = AcornError.from(error)
                    if e.code == "already_decided" { hide([a.id]) } else { failed = failed ?? e }
                }
                working.remove(a.id)
            }
            error = failed
            if failed != nil { Haptics.error() } else if decision == .deny { Haptics.warning() } else { Haptics.success() }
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
