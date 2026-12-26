import Foundation

/// A file or folder that the user has picked or dropped on the app.
enum PickedFile {
    /// Outside its own folder the app may look only between these two calls.
    static func access<T>(_ url: URL, _ look: (URL) throws -> T) rethrows -> T {
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        // An address remembers the size of its file; the file may be another one by now.
        var url = url
        url.removeAllCachedResourceValues()
        return try look(url)
    }

    /// The bytes of a file. Its size is checked first: anybody can have made it.
    static func data(of url: URL, atMost bytes: Int, tooLarge: AcornError) throws -> Data {
        try access(url) { url in
            guard try url.resourceValues(forKeys: [.fileSizeKey]).fileSize ?? 0 <= bytes else { throw tooLarge }
            return try Data(contentsOf: url)
        }
    }
}
