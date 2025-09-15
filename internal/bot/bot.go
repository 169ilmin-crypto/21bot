package bot

import (
	"database/sql"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func NewBot() (*Bot, error) {
	token := os.Getenv("TELEGRAM_BOT_TOKEN")
	if token == "" {
		return nil, fmt.Errorf("TELEGRAM_BOT_TOKEN is not set")
	}

	botAPI, err := tgbotapi.NewBotAPI(token)
	if err != nil {
		return nil, fmt.Errorf("failed to create bot API: %w", err)
	}

	// Включаем debug только в режиме разработки
	debug := os.Getenv("BOT_DEBUG") == "true"
	botAPI.Debug = debug

	log.Printf("✅ Authorized on account @%s", botAPI.Self.UserName)

	return &Bot{API: botAPI}, nil
}

func (b *Bot) SetDB(db *sql.DB) {
	b.DB = db
}

// Start - оригинальный метод для обратной совместимости
func (b *Bot) Start() {
	err := b.StartWithContext(nil)
	if err != nil {
		log.Printf("Bot stopped with error: %v", err)
	}
}

// StartWithContext - новый метод с поддержкой graceful shutdown
func (b *Bot) StartWithContext(stop <-chan os.Signal) error {
	// Удаляем webhook если он был установлен
	_, err := b.API.Request(tgbotapi.DeleteWebhookConfig{DropPendingUpdates: true})
	if err != nil {
		log.Printf("⚠️ Warning: failed to delete webhook: %v", err)
	}

	u := tgbotapi.NewUpdate(0)
	u.Timeout = 60

	// Увеличиваем таймаут для первого запроса
	u.Timeout = 10

	updates := b.API.GetUpdatesChan(u)

	log.Printf("🎯 Bot started, waiting for messages...")

	for {
		select {
		case <-stop:
			log.Println("🛑 Received stop signal, shutting down bot...")
			b.API.StopReceivingUpdates()
			return nil

		case update, ok := <-updates:
			if !ok {
				log.Println("⚠️ Updates channel closed")
				return fmt.Errorf("updates channel closed")
			}

			// Обрабатываем обновление в отдельной горутине
			go b.HandleUpdateSafe(update)
		}
	}
}

// HandleUpdateSafe - безопасная обработка обновлений с recovery от паники
func (b *Bot) HandleUpdateSafe(update tgbotapi.Update) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("💥 Panic in update handler: %v", r)

			var chatID int64
			if update.Message != nil {
				chatID = update.Message.Chat.ID
			} else if update.CallbackQuery != nil {
				chatID = update.CallbackQuery.Message.Chat.ID
			}

			if chatID != 0 {
				msg := tgbotapi.NewMessage(chatID, "❌ Произошла внутренняя ошибка. Попробуйте позже.")
				b.API.Send(msg)
			}
		}
	}()

	b.HandleUpdate(update)
}

// Метод для проверки health бота
func (b *Bot) HealthCheck() error {
	_, err := b.API.GetMe()
	if err != nil {
		return fmt.Errorf("bot health check failed: %w", err)
	}
	return nil
}

// Метод для отправки сообщения с retry логикой
func (b *Bot) SendMessageWithRetry(msg tgbotapi.Chattable, maxRetries int) error {
	var lastErr error

	for attempt := 1; attempt <= maxRetries; attempt++ {
		_, err := b.API.Send(msg)
		if err == nil {
			return nil
		}

		lastErr = err

		// Если это ошибка rate limiting, ждем дольше
		if strings.Contains(err.Error(), "Too Many Requests") {
			waitTime := time.Duration(attempt*attempt) * time.Second
			log.Printf("⏳ Rate limited, waiting %v (attempt %d/%d)", waitTime, attempt, maxRetries)
			time.Sleep(waitTime)
		} else if attempt < maxRetries {
			// Для других ошибок короткая задержка
			time.Sleep(time.Duration(attempt) * time.Second)
		}

		log.Printf("⚠️ Send message attempt %d/%d failed: %v", attempt, maxRetries, err)
	}

	return fmt.Errorf("failed to send message after %d attempts: %w", maxRetries, lastErr)
}

// Утилита для безопасной отправки сообщений
func (b *Bot) SendSafe(msg tgbotapi.Chattable) {
	err := b.SendMessageWithRetry(msg, 3)
	if err != nil {
		log.Printf("❌ Failed to send message: %v", err)
	}
}
