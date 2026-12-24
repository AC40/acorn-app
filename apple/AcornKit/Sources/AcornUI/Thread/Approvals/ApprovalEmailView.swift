import SwiftUI

/// An outgoing email on its card: read it, or change it before it goes out.
struct ApprovalEmailView: View {
    var original: EmailEdit
    /// The account it leaves from; that is fixed.
    var from: String?
    /// The changed mail; nil while it is as the bot wrote it.
    @Binding var edited: EmailEdit?
    var canEdit: Bool

    @State private var editing = false
    @State private var to = ""
    @State private var cc = ""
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
        }
        .acornSurface(AcornColor.sunken.opacity(0.6), radius: Radius.m, stroke: edited == nil ? AcornColor.hairline : AcornColor.accent.opacity(0.4))
        .onChange(of: canEdit) { if !canEdit { editing = false } }
    }

    private func reading(_ m: EmailEdit) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            if let from { line("From", from) }
            line("To", m.to.joined(separator: ", "))
            if !m.cc.isEmpty { line("Cc", m.cc.joined(separator: ", ")) }
            line("Subject", m.subject)
            // All of it, never in a box that scrolls: a yes is for every line.
            Text(m.text).font(.acornCallout).foregroundStyle(AcornColor.ink).textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.top, 3)
            // Beside the buttons, the first lines of a long mail are out of sight.
            if m.text.count > 300 {
                Divider().padding(.vertical, 3)
                Label("Goes to \((m.to + m.cc).joined(separator: ", "))", systemImage: "paperplane").font(.acornCaption.weight(.medium))
                    .foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(10)
    }

    private func line(_ label: String, _ value: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Text(label).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).frame(width: textScaled(48), alignment: .leading)
            Text(value).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink).textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
        }
        .accessibilityElement(children: .combine)
    }

    private var fields: some View {
        VStack(alignment: .leading, spacing: 7) {
            if let from { line("From", from) }
            field("To", $to)
            field("Cc", $cc)
            field("Subject", $subject)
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
        .onChange(of: [to, cc, subject, text]) { store() }
    }

    private func field(_ label: String, _ value: Binding<String>) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Text(label).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).frame(width: textScaled(48), alignment: .leading)
            TextField(label, text: value).textFieldStyle(.plain).font(.acornCallout)
                .labelsHidden()
                .padding(.horizontal, 8).padding(.vertical, 5)
                .acornSurface(AcornColor.surface, radius: Radius.s)
                #if os(iOS)
                .keyboardType(label == "Subject" ? .default : .emailAddress)
                .textInputAutocapitalization(label == "Subject" ? .sentences : .never)
                #endif
                .autocorrectionDisabled(label != "Subject")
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
        subject = m.subject
        text = m.text
    }

    private func store() {
        let now = EmailEdit(to: EmailEdit.addresses(to), cc: EmailEdit.addresses(cc), subject: subject, text: text)
        edited = now == original ? nil : now
    }
}
