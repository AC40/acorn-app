import SwiftUI

struct NewPassword {
    var text = ""
    var again = ""

    private static let serverMinPassword = 8

    var isReady: Bool { text.count >= Self.serverMinPassword && text == again }

    var problem: String? {
        if !text.isEmpty, text.count < Self.serverMinPassword { return String(localized: "Use at least 8 characters.") }
        if !again.isEmpty, again != text { return String(localized: "Passwords don’t match.") }
        return nil
    }
}

struct NewPasswordFields: View {
    @Binding var password: NewPassword
    var identifier: String

    var body: some View {
        SecureField("Password", text: $password.text).textContentType(.newPassword).accessibilityIdentifier(identifier)
        SecureField("Confirm password", text: $password.again).textContentType(.newPassword).accessibilityIdentifier(identifier + ".again")
    }
}
