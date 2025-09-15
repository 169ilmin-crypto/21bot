package bot

import (
	"database/sql"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

type User struct {
	ID               int    `json:"id"`
	TelegramID       int64  `json:"telegram_id"`
	PlatformUsername string `json:"platform_username"` // ДОБАВЬТЕ это поле
	CampusSchedule   string `json:"campus_schedule"`   // ДОБАВЬТЕ это поле
	Hobbies          string `json:"hobbies"`           // ДОБАВЬТЕ это поле
	IsActive         bool   `json:"is_active"`
}

// Добавьте если нужно другие структуры
type Bot struct {
	API *tgbotapi.BotAPI
	DB  *sql.DB
}
