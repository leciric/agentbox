package state

// The chat reads whose plans TestChatReadsDoNotSort asks SQLite for.
const (
	ChatItemsSQL    = chatRowsSQL + chatItemsWhere
	LastChatItemSQL = chatRowsSQL + lastChatItemWhere
)
