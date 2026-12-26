import SwiftUI

/// An outgoing email on its card: read it, or change it before it goes out.
struct ApprovalEmailView: View {
    var original: EmailEdit
    /// The account it leaves from; that is fixed.
    var from: String?
    /// Where answers go, when that is another address.
    var replyTo: String?
    var files: [AttachmentRef] = []
    /// The changed mail; nil while it is as the bot wrote it.
    @Binding var edited: EmailEdit?
    var canEdit: Bool

    @State private var editing = false
    @State private var to = ""
    @State private var cc = ""
    @State private var bcc = ""
    @State private var subject = ""
    @State private var text = ""
    @FocusState private var focused: Bool

    var body: some View {
        let mail = edited ?? original
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 6) {
                Image(systemName: "envelope").accessibilityHidden(true)
                Text(edited == nil ? "Email" : "Email, changed by you")
                Spacer()
                if canEdit {
                    if edited != nil { Button("Undo Changes") { fill(original); edited = nil } .buttonStyle(.plain) }
                    Button(editing ? "Done" : "Edit") { toggle(mail) }
                        .buttonStyle(.plain).fontWeight(.semibold).foregroundStyle(AcornColor.accent)
                        .accessibilityLabel(editing ? "Done editing the email" : "Edit the email")
                }
            }
            .font(.acornMicro).foregroundStyle(edited == nil ? AcornColor.inkTertiary : AcornColor.accent)
            .padding(.horizontal, 10).padding(.vertical, 7)
            RowDivider(inset: 0)
            if editing { fields } else { reading(mail) }
            if !files.isEmpty { fileList(mail) }
        }
        .acornSurface(AcornColor.sunken.opacity(0.6), radius: Radius.m, stroke: edited == nil ? AcornColor.hairline : AcornColor.accent.opacity(0.4))
        .onChange(of: canEdit) { if !canEdit { editing = false } }
    }

    private func reading(_ m: EmailEdit) -> some View {
        var lines: [OutgoingLine] = []
        if let from { lines.append(OutgoingLine(label: String(localized: "From"), value: from)) }
        if let replyTo { lines.append(OutgoingLine(label: String(localized: "Answers"), value: replyTo)) }
        lines.append(OutgoingLine(label: String(localized: "To"), value: m.to.joined(separator: ", ")))
        if !m.cc.isEmpty { lines.append(OutgoingLine(label: String(localized: "Cc"), value: m.cc.joined(separator: ", "))) }
        if !m.bcc.isEmpty { lines.append(OutgoingLine(label: String(localized: "Bcc"), value: m.bcc.joined(separator: ", "), note: "The others don’t see this.")) }
        lines.append(OutgoingLine(label: String(localized: "Subject"), value: m.subject))
        return OutgoingText(lines: lines, people: m.to + m.cc + m.bcc, text: m.text)
    }

    /// What goes out with the mail. A name does not say what is in a file, so
    /// each one opens.
    private func fileList(_ m: EmailEdit) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            RowDivider(inset: 0)
            FlowLayout(spacing: 6) {
                ForEach(files.filter { m.files.contains($0.id) }) { file in
                    HStack(spacing: 2) {
                        AttachmentChip(attachment: file).accessibilityHint("Opens the file")
                        if canEdit {
                            Button { remove(file, from: m) } label: { Image(systemName: "xmark") }
                                .buttonStyle(.acornIcon(size: 22))
                                .help("Send the email without this file")
                                .accessibilityLabel("Remove \(file.name)")
                        }
                    }
                }
            }
            .padding(.horizontal, 10)
            if m.files.isEmpty {
                Text("No files go out.").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).padding(.horizontal, 10)
            }
        }
        .padding(.bottom, 10)
    }

    private func remove(_ file: AttachmentRef, from mail: EmailEdit) {
        var now = mail
        now.files.removeAll { $0 == file.id }
        Motion.toggle(opening: false) { edited = now == original ? nil : now }
    }

    private var fields: some View {
        VStack(alignment: .leading, spacing: 7) {
            if let from { OutgoingLine(label: String(localized: "From"), value: from) }
            if let replyTo { OutgoingLine(label: String(localized: "Answers"), value: replyTo) }
            field(String(localized: "To"), $to)
            field(String(localized: "Cc"), $cc)
            if !original.bcc.isEmpty { field(String(localized: "Bcc"), $bcc) }
            field(String(localized: "Subject"), $subject)
            TextEditor(text: $text)
                .font(.acornCallout)
                .scrollContentBackground(.hidden)
                .frame(minHeight: 110, maxHeight: 260)
                .fixedSize(horizontal: false, vertical: true)
                .padding(.horizontal, 5).padding(.vertical, 6)
                .acornSurface(AcornColor.surface, radius: Radius.s)
                .focused($focused)
                .accessibilityLabel("Text of the email")
        }
        .padding(10)
        .onChange(of: [to, cc, bcc, subject, text]) { store() }
    }

    private func field(_ label: String, _ value: Binding<String>) -> some View {
        let isSubject = label == String(localized: "Subject")
        return HStack(alignment: .firstTextBaseline, spacing: 8) {
            Text(label).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).frame(width: textScaled(48), alignment: .leading)
            TextField(label, text: value).textFieldStyle(.plain).font(.acornCallout)
                .labelsHidden()
                .padding(.horizontal, 8).padding(.vertical, 5)
                .acornSurface(AcornColor.surface, radius: Radius.s)
                #if os(iOS)
                .keyboardType(isSubject ? .default : .emailAddress)
                .textInputAutocapitalization(isSubject ? .sentences : .never)
                #endif
                .autocorrectionDisabled(!isSubject)
                .accessibilityLabel(label)
        }
    }

    private func toggle(_ mail: EmailEdit) {
        if editing { Motion.toggle(opening: false) { editing = false }; return }
        fill(mail)
        Motion.toggle(opening: true) { editing = true }
        focused = true
    }

    private func fill(_ m: EmailEdit) {
        to = m.to.joined(separator: ", ")
        cc = m.cc.joined(separator: ", ")
        bcc = m.bcc.joined(separator: ", ")
        subject = m.subject
        text = m.text
    }

    private func store() {
        let now = EmailEdit(to: EmailEdit.addresses(to), cc: EmailEdit.addresses(cc), bcc: EmailEdit.addresses(bcc), subject: subject, text: text,
                            files: (edited ?? original).files)
        edited = now == original ? nil : now
    }
}
