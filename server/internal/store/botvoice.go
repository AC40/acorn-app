package store

// migrationBotVoice gives a bot its own voice (domain.BotVoice as JSON, NULL
// = the voice from Settings).
const migrationBotVoice = `
ALTER TABLE bots ADD COLUMN voice TEXT;
`
