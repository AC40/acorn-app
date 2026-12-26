import SwiftUI

/// Above the message field: the passages the message quotes. With two or
/// more, each has a line for a comment of its own; with one, the message
/// itself is the comment.
struct DraftQuotesBar: View {
    var focus: ThreadFocus
    var bot: Bot
    @FocusState private var commenting: String?

    var body: some View {
        @Bindable var draft = focus.draft
        ScrollView {
            VStack(alignment: .leading, spacing: 0) {
                ForEach($draft.quotes) { $q in
                    if q.id != draft.quotes.first?.id { RowDivider(inset: 10) }
                    row($q)
                }
            }
        }
        .scrollBounceBehavior(.basedOnSize)
        .defaultScrollAnchor(.bottom, for: .sizeChanges)
        .frame(maxHeight: 230)
        .fixedSize(horizontal: false, vertical: true)
        .onChange(of: draft.commentFocus, initial: true) { _, id in
            guard let id else { return }
            draft.commentFocus = nil
            // Once its row is there.
            Task { commenting = id }
        }
        .onChange(of: commenting) { _, id in draft.isCommenting = id != nil }
        .onDisappear { draft.isCommenting = false }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Quotes in this message")
        .accessibilityIdentifier("draft-quotes")
    }

    private func row(_ q: Binding<DraftQuote>) -> some View {
        let quote = q.wrappedValue.quote
        return HStack(alignment: .top, spacing: 8) {
            RoundedRectangle(cornerRadius: 1.5).fill(AcornColor.accent).frame(width: 3).frame(minHeight: 28)
            VStack(alignment: .leading, spacing: 3) {
                Button { focus.show(quote) } label: {
                    VStack(alignment: .leading, spacing: 1) {
                        QuoteSourceLine(text: QuoteText.title(quote, bot: bot))
                            .font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.accent)
                        Text(quote.quote).font(quote.file == nil ? .acornCaption : .system(size: 11, design: .monospaced))
                            .foregroundStyle(AcornColor.inkSecondary)
                            .lineLimit(focus.draft.quotes.count > 1 ? 2 : 3).multilineTextAlignment(.leading)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .help(quote.file == nil ? "Show the message" : "Show the file")
                if focus.draft.quotes.count > 1 || quote.hasComment {
                    TextField("Comment on this part", text: Binding(get: { q.wrappedValue.quote.comment ?? "" },
                                                                    set: { q.wrappedValue.quote.comment = $0.isEmpty ? nil : $0 }), axis: .vertical)
                        .textFieldStyle(.plain)
                        .font(.acornCallout)
                        .foregroundStyle(AcornColor.ink)
                        .lineLimit(1...4)
                        .focused($commenting, equals: q.wrappedValue.id)
                        .onSubmit { focus.draft.takeKeyboard() }
                        .accessibilityLabel("Comment on the quote of \(QuoteText.title(quote, bot: bot))")
                        .accessibilityIdentifier("quote.comment")
                }
            }
            Button {
                let id = q.wrappedValue.id
                withAnimation(Motion.exit) { focus.draft.quotes.removeAll { $0.id == id } }
            } label: {
                Image(systemName: "xmark")
            }
            .buttonStyle(.acornIcon(size: 22))
            .help("Remove this quote")
            .accessibilityLabel("Remove the quote")
        }
        .fixedSize(horizontal: false, vertical: true)
        .padding(.horizontal, 10).padding(.vertical, 7)
    }
}

extension QuoteText {
    /// Whose words, or which lines of which file.
    static func title(_ q: MessageQuote, bot: Bot) -> String {
        if let f = q.file { return "\(f.name), \(f.lines)" }
        return q.author.map { author($0, bot: bot).capitalizedFirst } ?? String(localized: "Quote")
    }
}

/// The quotes of a sent message, each with its comment under it.
struct QuotedPassages: View {
    var quotes: [MessageQuote]
    var bot: Bot
    @Environment(ThreadFocus.self) private var focus: ThreadFocus?

    var body: some View {
        ForEach(Array(quotes.enumerated()), id: \.offset) { _, q in
            VStack(alignment: .trailing, spacing: 4) {
                Button { focus?.show(q) } label: {
                    QuoteBox(title: QuoteText.title(q, bot: bot), text: q.quote, isCode: q.file != nil, lines: 6)
                }
                .buttonStyle(.plain)
                .help(q.file == nil ? "Show the message" : "Show the file")
                .accessibilityLabel("Quote of \(QuoteText.title(q, bot: bot)): \(q.excerpt)")
                if let c = q.comment, q.hasComment {
                    Text(c).font(.acornMessage).foregroundStyle(AcornColor.ink)
                        .textSelection(.enabled)
                        .padding(.horizontal, 14).padding(.vertical, 9)
                        .background(AcornColor.userBubble, in: BubbleShape())
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .frame(maxWidth: 420, alignment: .trailing)
        }
    }
}

/// Where a quote is from. Versions of a file differ at the end of its name
/// ("… v12.pdf", "… v13.pdf"), and a cut in the middle of the line took just
/// that part away: here the end always stays.
struct QuoteSourceLine: View {
    var text: String
    private static let end = 22

    var body: some View {
        if text.count > Self.end * 2 {
            ViewThatFits(in: .horizontal) {
                Text(text).lineLimit(1)
                HStack(spacing: 0) {
                    Text(text.dropLast(Self.end)).lineLimit(1).truncationMode(.tail)
                    Text(text.suffix(Self.end)).lineLimit(1).fixedSize()
                }
            }
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(text)
        } else {
            Text(text).lineLimit(1).truncationMode(.middle)
        }
    }
}
