package state

// The reads of one chat whose plans TestChatReadsDoNotSort asks SQLite for.
var (
	ChatItemsSQL      = chatRowsSQL + chatItemsWhere
	LastChatItemSQL   = chatRowsSQL + lastChatItemWhere
	LastChatLineSQL   = lastChatTextSQL(lineKinds)
	LastChatAnswerSQL = lastChatTextSQL(answerKinds)
)

const ToPackSQL = toPackSQL
