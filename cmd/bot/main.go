package main

import (
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"21bot/internal/bot"
	"21bot/internal/database"

	_ "github.com/joho/godotenv/autoload"
)

func main() {
	log.Println("🎅 Starting Secret Santa Bot...")

	// Инициализация базы данных
	db, err := database.InitDB()
	if err != nil {
		log.Fatal("Failed to initialize database:", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			log.Printf("Error closing database: %v", err)
		}
	}()

	// Создание бота
	tgBot, err := bot.NewBot()
	if err != nil {
		log.Fatal("Failed to create bot:", err)
	}

	// Подключение базы данных к боту
	tgBot.SetDB(db)

	// Настройка graceful shutdown
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM, syscall.SIGINT)

	// Запускаем планировщик розыгрышей в отдельной горутине
	schedulerDone := make(chan struct{})
	go func() {
		defer close(schedulerDone)
		startLotteryScheduler(tgBot, stop)
	}()

	// Запуск бота с обработкой ошибок
	botDone := make(chan struct{})
	go func() {
		defer close(botDone)
		startBotWithRetry(tgBot, stop)
	}()

	log.Println("🎄 Bot is ready! Press Ctrl+C to stop...")

	// Ожидаем сигнал остановки
	<-stop
	log.Println("🛑 Shutting down...")

	// Ждем завершения горутин (с таймаутом)
	shutdownTimeout := time.NewTimer(10 * time.Second)
	defer shutdownTimeout.Stop()

	select {
	case <-botDone:
		log.Println("✅ Bot stopped gracefully")
	case <-shutdownTimeout.C:
		log.Println("⚠️ Bot shutdown timeout")
	}

	select {
	case <-schedulerDone:
		log.Println("✅ Scheduler stopped gracefully")
	case <-shutdownTimeout.C:
		log.Println("⚠️ Scheduler shutdown timeout")
	}

	log.Println("👋 Goodbye!")
}

// startBotWithRetry запускает бота с повторными попытками при конфликтах
func startBotWithRetry(tgBot *bot.Bot, stop <-chan os.Signal) {
	maxRetries := 5
	baseDelay := 5 * time.Second

	for attempt := 1; attempt <= maxRetries; attempt++ {
		select {
		case <-stop:
			log.Println("🛑 Bot startup cancelled by stop signal")
			return
		default:
		}

		log.Printf("🚀 Attempting to start bot (attempt %d/%d)", attempt, maxRetries)

		err := tgBot.StartWithContext(stop)
		if err == nil {
			log.Println("✅ Bot stopped normally")
			return
		}

		log.Printf("❌ Bot error (attempt %d): %v", attempt, err)

		if attempt < maxRetries {
			// Экспоненциальная задержка с jitter
			delay := time.Duration(attempt) * baseDelay
			log.Printf("⏳ Waiting %v before retry...", delay)

			select {
			case <-time.After(delay):
				continue
			case <-stop:
				log.Println("🛑 Bot retry cancelled by stop signal")
				return
			}
		}
	}

	log.Printf("💥 Failed to start bot after %d attempts", maxRetries)
}

// startLotteryScheduler запускает ежедневную проверку в 22:00
func startLotteryScheduler(bot *bot.Bot, stop <-chan os.Signal) {
	log.Println("🎅 Планировщик розыгрышей запущен")

	// Проверяем каждые 30 секунд, не настало ли время розыгрыша
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	// Переменная для отслеживания последнего дня розыгрыша
	var lastLotteryDay int

	for {
		select {
		case <-stop:
			log.Println("🛑 Остановка планировщика розыгрышей...")
			return

		case now := <-ticker.C:
			currentDay := now.YearDay()

			// Запускаем в 22:00 и только если еще не проводили розыгрыш сегодня
			if now.Hour() == 22 && now.Minute() == 0 && lastLotteryDay != currentDay {
				log.Printf("🎄 Запуск ежедневного розыгрыша: %s", now.Format("2006-01-02 15:04:05"))

				// Запускаем розыгрыш в отдельной горутине чтобы не блокировать планировщик
				go func(day int) {
					err := bot.RunDailyLottery()
					if err != nil {
						log.Printf("❌ Ошибка при запуске розыгрыша: %v", err)
					} else {
						log.Println("✅ Розыгрыш успешно завершен")
						lastLotteryDay = day
					}
				}(currentDay)

				// Ждем 2 минуты чтобы избежать повторного запуска
				select {
				case <-time.After(2 * time.Minute):
				case <-stop:
					return
				}
			}
		}
	}
}
