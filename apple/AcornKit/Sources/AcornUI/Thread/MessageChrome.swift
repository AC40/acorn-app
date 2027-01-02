import SwiftUI

struct MessageChrome<Message: View>: ViewModifier {
    var message: Message
    var item: Item
    var bot: Bot
    var trailing: Bool
    var inset: CGFloat = 0
    var continues = false
    var gapBelow: CGFloat = 0

    @Environment(ThreadFocus.self) private var focus: ThreadFocus?
    @Environment(AcornStore.self) private var store
    @State private var hovering = false
    @State private var showsPicker = false
    #if os(macOS)
    @State private var pointer = Pointer()
    @State private var pickerPlace = CGRect.zero
    #endif
    @State private var swipe: CGFloat = 0
    @State private var selectsText = false

    func body(content: Content) -> some View {
        chrome(content)
        #if os(macOS)
        .modifier(ActionsBelow(item: item, bot: bot, inset: inset, trailing: trailing, isOn: hasLineBelow, shows: showsActions, gapBelow: gapBelow))
        .background { Color.clear.contentShape(Rectangle()) }
        .environment(\.showsMessageActions, showsActions)
        .onContinuousHover(coordinateSpace: .local) { phase in
            switch phase {
            case .active(let place):
                pointer.place = place
                if !hovering { hovering = true }
            case .ended: hovering = false
            }
        }
        .popover(isPresented: $showsPicker, attachmentAnchor: .rect(.rect(pickerPlace)), arrowEdge: .bottom) { picker }
        .steadyMenu { fittingMenu }
        .padding(.bottom, hasLineBelow ? -min(gapBelow, MessageActions.height) : 0)
        #endif
    }

    private var now: Item? { focus.now(item) }

    @ViewBuilder private var fittingMenu: some View {
        if item.unsentId != nil { unsentMenu } else if item.isMessage { menu } else { copyOnly }
    }

    private func chrome(_ content: Content) -> some View {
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
        .environment(\.isMessageText, item.isSentOrUnsentMessage)
        .environment(\.quoteSource, item.isMessage && item.unsentId == nil ? QuoteSource(item) : nil)
        .overlay(alignment: .topLeading) { pickBar }
        .coordinateSpace(.named(TextPick.space))
        #endif
        .animation(Motion.standard, value: item.reactions)
        .background {
            if focus?.markedItemId == item.id {
                RoundedRectangle(cornerRadius: Radius.l, style: .continuous)
                    .fill(AcornColor.amber.opacity(0.14))
                    .padding(-6)
                    .transition(.opacity.animation(Motion.fade))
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
        #if os(iOS)
        .readableMenu(of: message, trailing: trailing) { fittingMenu }
        .popover(isPresented: $showsPicker) { picker }
        .sheet(isPresented: $selectsText) {
            SelectTextSheet(text: item.text ?? "") { focus?.draft.quote(MessageQuote(ReplyRef(item: item, quote: $0))) }
        }
        #endif
    }

    private var picker: some View {
        EmojiPicker(selected: { item.hasUserReaction($0) }) { toggle($0) }
    }

    @ViewBuilder private var menu: some View {
        #if os(macOS)
        ReactionPalette(isMine: item.hasUserReaction, toggle: { if now?.hasUserReaction($0) == item.hasUserReaction($0) { toggle($0) } }) {
            pickerPlace = CGRect(origin: pointer.place, size: CGSize(width: 1, height: 1))
            showsPicker = true
        }
        #else
        Section {
            Text(item.createdAt, format: .dateTime.weekday().hour().minute())
        }
        ControlGroup {
            ForEach(QuickReactions.emoji, id: \.self) { e in
                Button(e) { toggle(e) }
            }
        }
        .menuPalette()
        Button("More Reactions…", systemImage: "face.smiling") { showsPicker = true }
        #endif
        Divider()
        Button("Reply", systemImage: "arrowshape.turn.up.left") { focus.reply(to: item) }
        #if os(iOS)
        if item.text?.isEmpty == false {
            Button("Select Text…", systemImage: "selection.pin.in.out") { selectsText = true }
        }
        #endif
        copyOnly
    }

    @ViewBuilder private var unsentMenu: some View {
        UnsentActions(item: item)
        Divider()
        copyOnly
    }

    @ViewBuilder private var copyOnly: some View {
        if item.text?.isEmpty == false {
            Button("Copy", systemImage: "doc.on.doc") { if let text = focus.latest(item).text { Clipboard.copy(text) } }
        }
        ReadAloudButton(item: item, bot: bot)
    }

    #if os(macOS)
    private final class Pointer {
        var place = CGPoint.zero
    }

    private var takesActions: Bool {
        item.isMessage && item.unsentId == nil && item.kind != .routineRun
    }

    private var hasLineBelow: Bool { item.isSentOrUnsentMessage && item.kind != .routineRun && !continues && gapBelow > 0 }
    private var showsActions: Bool { takesActions && hovering }

    @State private var pickBarWidth: CGFloat = 140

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
    static var swipeDistance: CGFloat { 56 }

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

#if os(macOS)
struct MessageActions: View {
    static var height: CGFloat { textScaled(20) }

    var item: Item
    var bot: Bot
    @Environment(ThreadFocus.self) private var focus: ThreadFocus?

    var body: some View {
        HStack(spacing: 2) {
            Button { focus?.draft.reply(to: item) } label: { Image(systemName: "arrowshape.turn.up.left") }
                .help("Reply")
                .accessibilityLabel("Reply")
            if let text = item.text, !text.isEmpty {
                CopyButton(text: text, keepsStyle: true)
            }
            ReadAloudButton(item: item, bot: bot).labelStyle(.iconOnly)
            Text(item.createdAt, format: .dateTime.hour().minute())
                .font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
                .padding(.leading, 4)
        }
        .buttonStyle(.acornIcon(size: 20, isQuiet: true))
        .fixedSize()
        .accessibilityIdentifier("message-actions")
    }
}

private struct ActionsBelow: ViewModifier {
    var item: Item
    var bot: Bot
    var inset: CGFloat
    var trailing: Bool
    var isOn: Bool
    var shows: Bool
    var gapBelow: CGFloat
    private static let iconMargin: CGFloat = 5

    func body(content: Content) -> some View {
        VStack(alignment: trailing ? .trailing : .leading, spacing: 0) {
            content
            if isOn {
                ZStack {
                    if shows {
                        MessageActions(item: item, bot: bot)
                    }
                }
                .frame(height: MessageActions.height)
                .padding(.leading, trailing ? 0 : inset - Self.iconMargin)
                .padding(.trailing, trailing ? Self.iconMargin : 0)
                .padding(.top, 4)
                .transition(.opacity)
                .animation(Motion.fade, value: shows)
            }
        }
    }
}

extension EnvironmentValues {
    @Entry var showsMessageActions = false
}
#endif

#if os(iOS)
/// A pull to the right on a message. It begins only for a clear move to the
/// right: a `DragGesture` begins with any move, and in a quick flick it came
/// before the scroll view, which then did not scroll.
private struct ReplySwipe: UIGestureRecognizerRepresentable {
    var isEnabled: Bool
    var onMove: (CGFloat) -> Void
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

private struct ThreadChrome<Message: View>: ViewModifier {
    var message: Message
    var item: Item
    var bot: Bot
    var trailing: Bool
    var inset: CGFloat
    var continues: Bool
    var gapBelow: CGFloat
    @Environment(\.threadKind) private var kind
    @Environment(ThreadFocus.self) private var focus: ThreadFocus?
    @State private var selectsText = false

    func body(content: Content) -> some View {
        Group {
            if kind.takesReplies {
                content.modifier(MessageChrome(message: message, item: item, bot: bot, trailing: trailing, inset: inset, continues: continues, gapBelow: gapBelow))
            } else {
                content
                #if os(iOS)
                .acornLiftGround(!trailing)
                #endif
                .readableMenu(of: message, trailing: trailing) {
                    if item.text?.isEmpty == false {
                        #if os(iOS)
                        Button("Select Text…", systemImage: "selection.pin.in.out") { selectsText = true }
                        #endif
                        Button("Copy", systemImage: "doc.on.doc") { if let text = focus.latest(item).text { Clipboard.copy(text) } }
                    }
                    ReadAloudButton(item: item, bot: bot)
                }
                #if os(iOS)
                .sheet(isPresented: $selectsText) { SelectTextSheet(text: item.text ?? "", onQuote: nil) }
                #endif
            }
        }
        #if os(iOS)
        .environment(\.selectsTextInPlace, false)
        #endif
    }
}

extension View {
    func messageChrome(_ item: Item, bot: Bot, trailing: Bool = false, inset: CGFloat = 0, continues: Bool = false, gapBelow: CGFloat = 0) -> some View {
        modifier(ThreadChrome(message: self, item: item, bot: bot, trailing: trailing, inset: inset, continues: continues, gapBelow: gapBelow))
    }
}
