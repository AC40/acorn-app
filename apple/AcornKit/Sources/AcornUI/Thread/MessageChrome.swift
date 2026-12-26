import SwiftUI

/// What every message gets: the quote of a reply above it, reaction chips
/// under it, a menu (right click / long press), on the Mac actions on
/// hover and a bar on selected text, on the iPhone swipe right to reply, and a glow after a jump.
struct MessageChrome: ViewModifier {
    var item: Item
    var bot: Bot
    /// Where the chips line up: trailing under the user's bubble.
    var trailing: Bool
    /// Leading space of the bot's content (the avatar column on the Mac).
    var inset: CGFloat = 0

    @Environment(ThreadFocus.self) private var focus: ThreadFocus?
    @Environment(AcornStore.self) private var store
    /// The pointer is on the message's row or on the bar.
    @State private var hovering = false
    /// "More Reactions…" of the menu: the bar shows, for the picker to hang on.
    @State private var wantsPicker = false
    @State private var showsPicker = false
    @State private var swipe: CGFloat = 0
    @State private var selectsText = false

    func body(content: Content) -> some View {
        VStack(alignment: trailing ? .trailing : .leading, spacing: 5) {
            content
                .environment(\.searchMarks, focus?.find.marks)
                .environment(\.searchMarkCurrent, focus?.find.isOpen == true && focus?.find.currentHit?.itemId == item.id)
            if !item.reactions.isEmpty {
                ReactionChips(item: item, alignment: trailing ? .trailing : .leading, onToggle: toggle)
                    .padding(.leading, inset)
                    .transition(.reveal)
            }
        }
        #if os(macOS)
        .environment(\.isMessageText, item.isMessage)
        .environment(\.quoteSource, item.isMessage && item.unsentId == nil ? QuoteSource(item) : nil)
        // The whole row counts, also the empty space beside short lines:
        // without this the pointer had to be on a letter.
        .background { Color.clear.contentShape(Rectangle()) }
        // At the top right corner, half above the message. The bar overlaps
        // its row, so the way to it has no gap, and it never lies on the
        // next message (where it looked like that one's). Of a message that
        // starts above the window it stays at the top of what is in view.
        .overlay(alignment: .topTrailing) {
            if showsBar {
                hoverBar
                    .offset(y: Self.barOffset)
                    .visualEffect { bar, g in
                        // The scroll view's space starts under the window's
                        // bar, where the text fades out for 28 points.
                        let hidden = 26 - (g.frame(in: .scrollView(axis: .vertical)).minY + Self.barOffset)
                        let room = (g.bounds(of: .named(TextPick.space))?.maxY ?? 0) - g.size.height - Self.barOffset
                        return bar.offset(y: max(0, min(hidden, room)))
                    }
                    .transition(.opacity.animation(Motion.fade))
            }
        }
        .onHover { hovering = $0 }
        .overlay(alignment: .topLeading) { pickBar }
        .coordinateSpace(.named(TextPick.space))
        #endif
        // Chips open in place, at the pace of a message; nothing jumps.
        .animation(Motion.standard, value: item.reactions)
        .background {
            if focus?.flashItemId == item.id {
                RoundedRectangle(cornerRadius: Radius.l, style: .continuous)
                    .fill(AcornColor.amber.opacity(0.14))
                    .padding(-6)
                    .transition(.opacity.animation(.easeOut(duration: 0.9)))
            }
        }
        #if os(iOS)
        .offset(x: swipe)
        .overlay(alignment: .leading) {
            if swipe > 0 {
                Image(systemName: "arrowshape.turn.up.left.fill")
                    .font(.system(size: 14, weight: .semibold))
                    .foregroundStyle(swipe > Self.swipeDistance ? AcornColor.accent : AcornColor.inkTertiary)
                    .frame(width: textScaled(30), height: textScaled(30))
                    .background(AcornColor.surface, in: Circle())
                    .offset(x: swipe - 40)
                    .opacity(min(1, swipe / Self.swipeDistance))
            }
        }
        .gesture(swipeGesture)
        .acornLiftGround(!trailing)
        #endif
        .contextMenu { if item.unsentId != nil { unsentMenu } else if item.isMessage { menu } else { copyOnly } }
        #if os(iOS)
        .popover(isPresented: $showsPicker) { picker }
        .sheet(isPresented: $selectsText) {
            SelectTextSheet(text: item.text ?? "") { focus?.draft.quote(MessageQuote(ReplyRef(item: item, quote: $0))) }
        }
        #endif
    }

    private var picker: some View {
        EmojiPicker(selected: { item.hasUserReaction($0) }) { toggle($0) }
    }

    // MARK: Menu

    @ViewBuilder private var menu: some View {
        #if os(macOS)
        // A palette in a Mac context menu draws its emoji as tinted template
        // images (a lone blue square, or nothing): a submenu of plain rows.
        Menu {
            ForEach(QuickReactions.emoji, id: \.self) { e in
                Toggle(e, isOn: Binding(get: { item.hasUserReaction(e) }, set: { _ in toggle(e) }))
            }
            Divider()
            Button("More Reactions…") {
                wantsPicker = true
                Task { showsPicker = true }
            }
        } label: {
            Label("React", systemImage: "face.smiling")
        }
        #else
        ControlGroup {
            ForEach(QuickReactions.emoji, id: \.self) { e in
                Button(e) { toggle(e) }
            }
        }
        .controlGroupStyle(.palette)
        Button("More Reactions…", systemImage: "face.smiling") { showsPicker = true }
        #endif
        Divider()
        Button("Reply", systemImage: "arrowshape.turn.up.left") { focus?.draft.reply(to: item) }
        #if os(iOS)
        if item.text?.isEmpty == false {
            Button("Select Text…", systemImage: "selection.pin.in.out") { selectsText = true }
        }
        #endif
        copyOnly
    }

    /// A message the server does not have yet: nobody can answer it.
    @ViewBuilder private var unsentMenu: some View {
        UnsentActions(item: item)
        Divider()
        copyOnly
    }

    @ViewBuilder private var copyOnly: some View {
        if let text = item.text, !text.isEmpty {
            Button("Copy", systemImage: "doc.on.doc") { Clipboard.copy(text) }
        }
        ReadAloudButton(item: item, bot: bot)
    }

    #if os(macOS)
    /// How far the bar reaches above the message.
    nonisolated static let barOffset: CGFloat = -20

    /// A routine's marker is a line in the thread, not a message to act on:
    /// its actions are in its menu.
    private var showsBar: Bool {
        guard item.isMessage, item.unsentId == nil, focus?.picked?.source.itemId != item.id else { return false }
        return (hovering && item.kind != .routineRun) || wantsPicker || showsPicker
    }

    private var hoverBar: some View {
        ActionBar {
            ForEach(QuickReactions.emoji.prefix(3), id: \.self) { e in
                Button { toggle(e) } label: { Text(e).font(.system(size: 14)) }
                    .help(item.hasUserReaction(e) ? "Remove \(e)" : "React \(e)")
            }
            Button { showsPicker = true } label: { Image(systemName: "face.smiling") }
                .help("More reactions")
                .accessibilityLabel("More reactions")
                .popover(isPresented: $showsPicker, arrowEdge: .bottom) { picker }
                .onChange(of: showsPicker) { _, shows in if !shows { wantsPicker = false } }
            ActionBarDivider()
            Button { focus?.draft.reply(to: item) } label: { Image(systemName: "arrowshape.turn.up.left") }
                .help("Reply")
                .accessibilityLabel("Reply")
            if let text = item.text, !text.isEmpty {
                Button { Clipboard.copy(text) } label: { Image(systemName: "doc.on.doc") }
                    .help("Copy")
                    .accessibilityLabel("Copy")
            }
            ReadAloudButton(item: item, bot: bot).labelStyle(.iconOnly)
        }
        .buttonStyle(.acornIcon(size: 24))
        .accessibilityIdentifier("message-actions")
    }

    @State private var pickBarWidth: CGFloat = 140

    /// Quote and Copy, just above selected text (as in T3 Code).
    @ViewBuilder private var pickBar: some View {
        if let pick = focus?.picked, pick.source.itemId == item.id {
            ActionBar {
                Button { focus?.quotePick() } label: { Label("Quote", systemImage: "text.quote") }
                    .help("Quote this part in your message. Quote more parts to comment on each.")
                ActionBarDivider()
                Button { Clipboard.copy(pick.text) } label: { Label("Copy", systemImage: "doc.on.doc") }
            }
            .buttonStyle(.acornBar)
            .accessibilityIdentifier("selection-actions")
            .onGeometryChange(for: CGRect.self) { $0.frame(in: .global) } action: {
                focus?.pickBarFrame = $0
                pickBarWidth = $0.width
            }
            .offset(x: max(0, pick.x - pickBarWidth / 2), y: pick.rect.minY - ActionBar<EmptyView>.height - 4)
            .transition(.opacity.animation(Motion.fade))
        }
    }
    #endif

    #if os(iOS)
    static let swipeDistance: CGFloat = 56

    private var swipeGesture: ReplySwipe {
        ReplySwipe(isEnabled: item.isMessage && item.unsentId == nil) { x in
            let reached = swipe <= Self.swipeDistance && x > Self.swipeDistance
            swipe = x < Self.swipeDistance ? max(0, x) : Self.swipeDistance + (x - Self.swipeDistance) * 0.25
            if reached { Haptics.tap() }
        } onEnd: { done in
            if done, swipe > Self.swipeDistance { focus?.draft.reply(to: item) }
            withAnimation(Motion.quick) { swipe = 0 }
        }
    }
    #endif

    private func toggle(_ emoji: String) {
        Haptics.tap()
        Task {
            do { try await focus?.toggleReaction(emoji, on: item) } catch { store.report(error) }
        }
    }
}

#if os(iOS)
/// A pull to the right on a message. It begins only for a clear move to the
/// right: a `DragGesture` begins with any move, and in a quick flick it came
/// before the scroll view, which then did not scroll.
private struct ReplySwipe: UIGestureRecognizerRepresentable {
    var isEnabled: Bool
    var onMove: (CGFloat) -> Void
    /// False: it was broken off.
    var onEnd: (Bool) -> Void

    final class Coordinator: NSObject, UIGestureRecognizerDelegate {
        func gestureRecognizerShouldBegin(_ g: UIGestureRecognizer) -> Bool {
            guard let pan = g as? UIPanGestureRecognizer else { return false }
            let t = pan.translation(in: pan.view), v = pan.velocity(in: pan.view)
            let d = t == .zero ? v : t
            return d.x > 0 && d.x > abs(d.y) * 1.6
        }
    }

    func makeCoordinator(converter: CoordinateSpaceConverter) -> Coordinator { Coordinator() }

    func makeUIGestureRecognizer(context: Context) -> UIPanGestureRecognizer {
        let pan = UIPanGestureRecognizer()
        pan.maximumNumberOfTouches = 1
        pan.delegate = context.coordinator
        pan.isEnabled = isEnabled
        return pan
    }

    func updateUIGestureRecognizer(_ pan: UIPanGestureRecognizer, context: Context) { pan.isEnabled = isEnabled }

    func handleUIGestureRecognizerAction(_ pan: UIPanGestureRecognizer, context: Context) {
        switch pan.state {
        case .began, .changed: onMove(pan.translation(in: pan.view).x)
        case .ended: onEnd(true)
        case .cancelled, .failed: onEnd(false)
        default: break
        }
    }
}
#endif

/// A task's thread is work to look at, and a side question is kept apart: their messages have only
/// "Copy" (no reactions, no reply).
private struct ThreadChrome: ViewModifier {
    var item: Item
    var bot: Bot
    var trailing: Bool
    var inset: CGFloat
    @Environment(\.threadKind) private var kind
    @State private var selectsText = false

    func body(content: Content) -> some View {
        Group {
            if kind.takesReplies {
                content.modifier(MessageChrome(item: item, bot: bot, trailing: trailing, inset: inset))
            } else {
                content
                #if os(iOS)
                .acornLiftGround(!trailing)
                #endif
                .contextMenu {
                    if let text = item.text, !text.isEmpty {
                        #if os(iOS)
                        Button("Select Text…", systemImage: "selection.pin.in.out") { selectsText = true }
                        #endif
                        Button("Copy", systemImage: "doc.on.doc") { Clipboard.copy(text) }
                    }
                    ReadAloudButton(item: item, bot: bot)
                }
                #if os(iOS)
                .sheet(isPresented: $selectsText) { SelectTextSheet(text: item.text ?? "", onQuote: nil) }
                #endif
            }
        }
        #if os(iOS)
        // A long press is for the whole message (its menu), not for one paragraph of it.
        .environment(\.selectsTextInPlace, false)
        #endif
    }
}

extension View {
    func messageChrome(_ item: Item, bot: Bot, trailing: Bool = false, inset: CGFloat = 0) -> some View {
        modifier(ThreadChrome(item: item, bot: bot, trailing: trailing, inset: inset))
    }
}
