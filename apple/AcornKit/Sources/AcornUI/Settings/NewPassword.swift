import SwiftUI

/// A new password that locks a file, typed twice.
struct NewPassword {
    var text = ""
    var again = ""

    /// As short as the server takes it.
    private static let shortest = 8

    var isReady: Bool { text.count >= Self.shortest && text == again }

    /// What is wrong with it so far; nil while nothing is.
    var problem: String? {
        if !text.isEmpty, text.count < Self.shortest { return String(localized: "Use at least 8 characters.") }
        if !again.isEmpty, again != text { return String(localized: "The two passwords are not the same.") }
        return nil
    }
}

/// The two fields of a new password, in a form.
struct NewPasswordFields: View {
    @Binding var password: NewPassword
    /// The start of the names for tests and VoiceOver.
    var identifier: String

    var body: some View {
        SecureField("Password", text: $password.text).textContentType(.newPassword).accessibilityIdentifier(identifier)
        SecureField("Again", text: $password.again).textContentType(.newPassword).accessibilityIdentifier(identifier + ".again")
    }
}
