// Package receiver is what the bot does with a user message: it acknowledges at once (the chat
// waits about 30 s) and answers through the agent afterwards.
//
// Users ask in free text. /token <kind> <value>, sent in a direct message, saves the user's own
// credentials: there is no shared account. /ia and /model save the AI and the model the user's
// answers run on. Whenever a credential is missing, the bot teaches step by step how to make it,
// but only in a direct message: in a space it never asks for nor teaches a token (nor posts a
// login link), it asks to be called in private. Files uploaded with the message are downloaded
// and handed to the agent; Google Drive files are not readable, and the answer says so.
//
// With a conversations store, each question continues the session of its subject: the chat
// thread, or in a direct message outside a thread the direct subject, which closes after
// DirectIdle or with /new. The subject is per user, so nobody resumes someone else's
// conversation in a shared thread. /sync refreshes the marketplace now instead of waiting for
// the next periodic refresh.
package receiver
