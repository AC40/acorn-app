// AcornComputer lets bots act on the user's Mac (PROTOCOL.md "Client computer").
//
// On macOS: `ComputerExecutor`, `ComputerSafety`, `ComputerPermissions`, overlay views.
// On iOS only the shared protocol types (`JSONValue`, `ComputerCapabilities`,
// `ComputerRequest`, `ComputerResponse`, `KeyCombo`, `ScreenGeometry`) are compiled,
// so a multiplatform app target can link this module unconditionally.
