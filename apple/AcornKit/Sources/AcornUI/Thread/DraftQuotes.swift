import SwiftUI

/// Above the message field: the passages the message quotes. With two or
/// more, each has a line for a comment of its own; with one, the message
/// itself is the comment.
struct DraftQuotesBar: View {
    @Bindable var focus: ThreadFocus
    var bot: Bot
    @FocusState private var commenting: String?

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 0) {
                ForEach($focus.quotes) { $q in
                    if q.id != focus.quotes.first?.id { RowDivider(inset: 10) }
                    row($q)
                }
            }
        }
        .scrollBounceBehavior(.basedOnSize)
        .defaultScrollAnchor(.bottom, for: .sizeChanges)
        .frame(maxHeight: 230)
        .fixedSize(horizontal: false, vertical: true)
        .onChange(of: focus.commentFocus, initial: true) { _, id in
            guard let id else { return }
            focus.commentFocus = nil
            // Once its row is there.
            Task { commenting = id }
        }
        .onChange(of: commenting) { _, id in focus.isCommenting = id != nil }
        .onDisappear { focus.isCommenting = false }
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
                            .lineLimit(focus.quotes.count > 1 ? 2 : 3).multilineTextAlignment(.leading)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .help(quote.file == nil ? "Show the message" : "Show the file")
                if focus.quotes.count > 1 || quote.hasComment {
                    TextField("Comment on this part", text: Binding(get: { q.wrappedValue.quote.comment ?? "" },
                                                                    set: { q.wrappedValue.quote.comment = $0.isEmpty ? nil : $0 }), axis: .vertical)
                        .textFieldStyle(.plain)
                        .font(.acornCallout)
                        .foregroundStyle(AcornColor.ink)
                        .lineLimit(1...4)
                        .focused($commenting, equals: q.wrappedValue.id)
                        .onSubmit { focus.composerFocus += 1 }
                        .accessibilityLabel("Comment on the quote of \(QuoteText.title(quote, bot: bot))")
                        .accessibilityIdentifier("quote.comment")
                }
            }
            Button {
                let id = q.wrappedValue.id
                withAnimation(Motion.gentle(Motion.exit)) { focus.quotes.removeAll { $0.id == id } }
            } label: {
                Image(systemName: "xmark").font(.system(size: 10, weight: .bold)).foregroundStyle(AcornColor.inkTertiary)
                    .frame(width: 22, height: 22).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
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
        return q.author.map { author($0, bot: bot).capitalizedFirst } ?? "Quote"
    }
}

extension ThreadFocus {
    /// Adds a passage to the message.
    func quote(_ q: MessageQuote) {
        guard quotes.count < MessageQuote.max else {
            notice = "At most \(MessageQuote.max) quotes fit in one message"
            return
        }
        // The same part twice says nothing more.
        guard !quotes.contains(where: { $0.quote.quote == q.quote && $0.quote.itemId == q.itemId && $0.quote.file == q.file }) else {
            composerFocus += 1
            return
        }
        let new = DraftQuote(q)
        quotes.append(new)
        if quotes.count > 1 { commentFocus = new.id } else { composerFocus += 1 }
    }

    /// Goes to the message, or opens the file at the lines.
    func show(_ q: MessageQuote) {
        if let f = q.file {
            guard let root = FileRoot(queryValue: f.root) else { return }
            openFile = FileReading(root: root, path: f.path, name: f.name, lines: f.fromLine...max(f.fromLine, f.toLine))
        } else if !q.itemId.isEmpty {
            go(to: q.itemId, seq: q.seq)
        }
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
                    HStack(spacing: 7) {
                        RoundedRectangle(cornerRadius: 1.5).fill(AcornColor.accent.opacity(0.7)).frame(width: 3)
                        VStack(alignment: .leading, spacing: 1) {
                            QuoteSourceLine(text: QuoteText.title(q, bot: bot))
                                .font(.acornMicro.weight(.semibold)).foregroundStyle(AcornColor.accent)
                            Text(q.quote).font(q.file == nil ? .acornCaption : .system(size: 11, design: .monospaced))
                                .foregroundStyle(AcornColor.inkSecondary).lineLimit(6).multilineTextAlignment(.leading)
                        }
                    }
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.horizontal, 8).padding(.vertical, 5)
                    .background(AcornColor.sunken.opacity(0.7), in: RoundedRectangle(cornerRadius: Radius.m, style: .continuous))
                    .contentShape(Rectangle())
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
