package bot

import (
	"database/sql"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// Список админов (Telegram ID)
var adminIDs []int64

// Инициализация списка админов из переменных окружения
func init() {
	adminStr := os.Getenv("ADMIN_IDS")
	if adminStr == "" {
		log.Println("⚠️ ADMIN_IDS not set, admin functions disabled")
		return
	}

	for _, idStr := range strings.Split(adminStr, ",") {
		idStr = strings.TrimSpace(idStr)
		if id, err := strconv.ParseInt(idStr, 10, 64); err == nil {
			adminIDs = append(adminIDs, id)
		}
	}

	log.Printf("👑 Loaded %d admin(s)", len(adminIDs))
}

// Проверка, является ли пользователь админом
func (b *Bot) isAdmin(userID int64) bool {
	for _, adminID := range adminIDs {
		if adminID == userID {
			return true
		}
	}
	return false
}

// Обработка админ команд
func (b *Bot) handleAdminCommand(message *tgbotapi.Message) bool {
	if !b.isAdmin(message.From.ID) {
		return false
	}

	chatID := message.Chat.ID
	command := message.Command()

	switch command {
	case "admin":
		b.showAdminMenu(chatID)
		return true
	case "stats":
		b.handleAdminStats(chatID)
		return true
	case "users":
		b.handleAdminUsers(chatID, message.CommandArguments())
		return true
	case "lottery":
		b.handleAdminLottery(chatID, message.CommandArguments())
		return true
	case "broadcast":
		b.handleAdminBroadcast(chatID, message.CommandArguments())
		return true
	case "export":
		b.handleAdminExport(chatID, message.CommandArguments())
		return true
	case "cleanup":
		b.handleAdminCleanup(chatID)
		return true
	}

	return false
}

// Главное админ меню
func (b *Bot) showAdminMenu(chatID int64) {
	msg := tgbotapi.NewMessage(chatID, `👑 *Админ панель Тайного Санты*

Доступные команды:
• /stats - 📊 Статистика системы
• /users [действие] - 👥 Управление пользователями
• /lottery [действие] - 🎰 Управление розыгрышами
• /broadcast <сообщение> - 📢 Рассылка всем пользователям
• /export [тип] - 📤 Экспорт данных
• /cleanup - 🧹 Очистка старых данных

*Примеры:*
• /users list - список всех пользователей
• /users deactivate @username - деактивировать пользователя
• /lottery run - запустить внеочередной розыгрыш
• /lottery stats - статистика розыгрышей
• /broadcast Привет всем! - отправить сообщение всем
• /export users - экспорт пользователей`)

	msg.ParseMode = "Markdown"
	b.API.Send(msg)
}

// Статистика системы
func (b *Bot) handleAdminStats(chatID int64) {
	var stats struct {
		TotalUsers       int
		ActiveUsers      int
		TotalMatches     int
		ConfirmedMatches int
		LatestRound      int
	}

	err := b.DB.QueryRow("SELECT * FROM get_bot_stats()").Scan(
		&stats.TotalUsers, &stats.ActiveUsers, &stats.TotalMatches,
		&stats.ConfirmedMatches, &stats.LatestRound,
	)
	if err != nil {
		log.Println("Error getting stats:", err)
		b.sendErrorMessage(chatID, "Не удалось получить статистику")
		return
	}

	// Дополнительная статистика
	var pendingStates, todayRegistrations int
	b.DB.QueryRow("SELECT COUNT(*) FROM user_states").Scan(&pendingStates)
	b.DB.QueryRow("SELECT COUNT(*) FROM users WHERE created_at::date = CURRENT_DATE").Scan(&todayRegistrations)

	// Статистика по последнему розыгрышу
	var lastRoundMatches, lastRoundConfirmed int
	if stats.LatestRound > 0 {
		b.DB.QueryRow(`
			SELECT COUNT(*), COUNT(*) FILTER (WHERE confirmed = TRUE) 
			FROM matches WHERE match_round = $1`,
			stats.LatestRound).Scan(&lastRoundMatches, &lastRoundConfirmed)
	}

	statsMsg := fmt.Sprintf(`📊 *Статистика системы*

👥 *Пользователи:*
• Всего: %d
• Активных: %d
• Зарегистрировались сегодня: %d
• В процессе регистрации: %d

🎁 *Матчи:*
• Всего создано: %d
• Подтверждено: %d
• Текущий раунд: %d

🎯 *Последний розыгрыш (раунд %d):*
• Создано матчей: %d
• Подтверждено: %d
• Процент подтверждений: %.1f%%

🕒 *Обновлено:* %s`,
		stats.TotalUsers, stats.ActiveUsers, todayRegistrations, pendingStates,
		stats.TotalMatches, stats.ConfirmedMatches, stats.LatestRound,
		stats.LatestRound, lastRoundMatches, lastRoundConfirmed,
		func() float64 {
			if lastRoundMatches > 0 {
				return float64(lastRoundConfirmed) / float64(lastRoundMatches) * 100
			}
			return 0
		}(),
		time.Now().Format("2006-01-02 15:04:05"),
	)

	msg := tgbotapi.NewMessage(chatID, statsMsg)
	msg.ParseMode = "Markdown"
	b.API.Send(msg)
}

// Управление пользователями
func (b *Bot) handleAdminUsers(chatID int64, args string) {
	parts := strings.Fields(args)
	if len(parts) == 0 {
		b.showUsersHelp(chatID)
		return
	}

	action := parts[0]
	switch action {
	case "list":
		b.handleUsersList(chatID)
	case "info":
		if len(parts) < 2 {
			b.sendErrorMessage(chatID, "Использование: /users info <telegram_id или @username>")
			return
		}
		b.handleUserInfo(chatID, parts[1])
	case "activate", "deactivate":
		if len(parts) < 2 {
			b.sendErrorMessage(chatID, fmt.Sprintf("Использование: /users %s <telegram_id или @username>", action))
			return
		}
		b.handleUserToggle(chatID, parts[1], action == "activate")
	case "delete":
		if len(parts) < 2 {
			b.sendErrorMessage(chatID, "Использование: /users delete <telegram_id или @username>")
			return
		}
		b.handleUserDelete(chatID, parts[1])
	default:
		b.showUsersHelp(chatID)
	}
}

func (b *Bot) showUsersHelp(chatID int64) {
	msg := tgbotapi.NewMessage(chatID, `👥 *Управление пользователями*

Доступные действия:
• /users list - список всех пользователей
• /users info <id/@username> - информация о пользователе
• /users activate <id/@username> - активировать
• /users deactivate <id/@username> - деактивировать
• /users delete <id/@username> - удалить пользователя

*Примеры:*
• /users info 123456789
• /users info @username
• /users deactivate ivan_petrov`)

	msg.ParseMode = "Markdown"
	b.API.Send(msg)
}

func (b *Bot) handleUsersList(chatID int64) {
	rows, err := b.DB.Query(`
		SELECT telegram_id, platform_username, is_active, created_at,
			   (SELECT COUNT(*) FROM matches WHERE giver_user_id = users.id AND confirmed = FALSE) as pending_matches
		FROM users 
		ORDER BY created_at DESC 
		LIMIT 20`)
	if err != nil {
		log.Println("Error getting users list:", err)
		b.sendErrorMessage(chatID, "Ошибка получения списка пользователей")
		return
	}
	defer rows.Close()

	var usersList strings.Builder
	usersList.WriteString("👥 *Последние 20 пользователей:*\n\n")

	count := 0
	for rows.Next() {
		var telegramID int64
		var username string
		var isActive bool
		var createdAt time.Time
		var pendingMatches int

		err := rows.Scan(&telegramID, &username, &isActive, &createdAt, &pendingMatches)
		if err != nil {
			continue
		}

		count++
		status := "✅"
		if !isActive {
			status = "❌"
		}

		pendingInfo := ""
		if pendingMatches > 0 {
			pendingInfo = fmt.Sprintf(" (🎁%d)", pendingMatches)
		}

		usersList.WriteString(fmt.Sprintf(
			"%d. %s [%s](%tg://user?id=%d)%s\n"+
				"   📅 %s\n\n",
			count, status, username, telegramID, pendingInfo,
			createdAt.Format("2006-01-02 15:04"),
		))
	}

	if count == 0 {
		usersList.WriteString("Пользователи не найдены.")
	}

	msg := tgbotapi.NewMessage(chatID, usersList.String())
	msg.ParseMode = "Markdown"
	b.API.Send(msg)
}

func (b *Bot) handleUserInfo(chatID int64, identifier string) {
	// Определяем, это ID или username
	var query string
	var param interface{}

	if strings.HasPrefix(identifier, "@") {
		// Username
		username := strings.TrimPrefix(identifier, "@")
		query = `
			SELECT u.id, u.telegram_id, u.platform_username, u.campus_schedule, u.hobbies,
				   u.is_active, u.created_at,
				   (SELECT COUNT(*) FROM matches WHERE giver_user_id = u.id) as total_given,
				   (SELECT COUNT(*) FROM matches WHERE giver_user_id = u.id AND confirmed = TRUE) as confirmed_given,
				   (SELECT COUNT(*) FROM matches WHERE receiver_user_id = u.id) as total_received
			FROM users u WHERE u.platform_username = $1`
		param = username
	} else {
		// Telegram ID
		if id, err := strconv.ParseInt(identifier, 10, 64); err == nil {
			query = `
				SELECT u.id, u.telegram_id, u.platform_username, u.campus_schedule, u.hobbies,
					   u.is_active, u.created_at,
					   (SELECT COUNT(*) FROM matches WHERE giver_user_id = u.id) as total_given,
					   (SELECT COUNT(*) FROM matches WHERE giver_user_id = u.id AND confirmed = TRUE) as confirmed_given,
					   (SELECT COUNT(*) FROM matches WHERE receiver_user_id = u.id) as total_received
				FROM users u WHERE u.telegram_id = $1`
			param = id
		} else {
			b.sendErrorMessage(chatID, "Неверный формат ID")
			return
		}
	}

	var user struct {
		ID               int
		TelegramID       int64
		PlatformUsername string
		CampusSchedule   string
		Hobbies          string
		IsActive         bool
		CreatedAt        time.Time
		TotalGiven       int
		ConfirmedGiven   int
		TotalReceived    int
	}

	err := b.DB.QueryRow(query, param).Scan(
		&user.ID, &user.TelegramID, &user.PlatformUsername, &user.CampusSchedule,
		&user.Hobbies, &user.IsActive, &user.CreatedAt, &user.TotalGiven,
		&user.ConfirmedGiven, &user.TotalReceived,
	)

	if err != nil {
		b.sendErrorMessage(chatID, "Пользователь не найден")
		return
	}

	status := "✅ Активен"
	if !user.IsActive {
		status = "❌ Неактивен"
	}

	infoMsg := fmt.Sprintf(`👤 *Информация о пользователе*

*Основные данные:*
• ID: %d
• Telegram: [%s](tg://user?id=%d)
• Платформа: %s
• Статус: %s
• Регистрация: %s

*Расписание:*
%s

*Интересы:*
%s

*Статистика:*
• Должен подарить: %d (подтвердил: %d)
• Должны подарить ему: %d
• Процент подтверждений: %.1f%%`,
		user.ID, user.PlatformUsername, user.TelegramID, user.PlatformUsername,
		status, user.CreatedAt.Format("2006-01-02 15:04:05"),
		user.CampusSchedule, user.Hobbies,
		user.TotalGiven, user.ConfirmedGiven, user.TotalReceived,
		func() float64 {
			if user.TotalGiven > 0 {
				return float64(user.ConfirmedGiven) / float64(user.TotalGiven) * 100
			}
			return 0
		}(),
	)

	msg := tgbotapi.NewMessage(chatID, infoMsg)
	msg.ParseMode = "Markdown"
	msg.DisableWebPagePreview = true
	b.API.Send(msg)
}

func (b *Bot) handleUserToggle(chatID int64, identifier string, activate bool) {
	var query string
	var param interface{}

	if strings.HasPrefix(identifier, "@") {
		username := strings.TrimPrefix(identifier, "@")
		query = "UPDATE users SET is_active = $1 WHERE platform_username = $2"
		param = username
	} else {
		if id, err := strconv.ParseInt(identifier, 10, 64); err == nil {
			query = "UPDATE users SET is_active = $1 WHERE telegram_id = $2"
			param = id
		} else {
			b.sendErrorMessage(chatID, "Неверный формат ID")
			return
		}
	}

	result, err := b.DB.Exec(query, activate, param)
	if err != nil {
		log.Printf("Error toggling user status: %v", err)
		b.sendErrorMessage(chatID, "Ошибка изменения статуса пользователя")
		return
	}

	rowsAffected, _ := result.RowsAffected()
	if rowsAffected == 0 {
		b.sendErrorMessage(chatID, "Пользователь не найден")
		return
	}

	action := "деактивирован"
	if activate {
		action = "активирован"
	}

	msg := tgbotapi.NewMessage(chatID, fmt.Sprintf("✅ Пользователь %s %s", identifier, action))
	b.API.Send(msg)
}

// Удаление пользователя
func (b *Bot) handleUserDelete(chatID int64, identifier string) {
	var query string
	var param interface{}

	if strings.HasPrefix(identifier, "@") {
		username := strings.TrimPrefix(identifier, "@")
		query = "DELETE FROM users WHERE platform_username = $1"
		param = username
	} else {
		if id, err := strconv.ParseInt(identifier, 10, 64); err == nil {
			query = "DELETE FROM users WHERE telegram_id = $1"
			param = id
		} else {
			b.sendErrorMessage(chatID, "Неверный формат ID")
			return
		}
	}

	result, err := b.DB.Exec(query, param)
	if err != nil {
		log.Printf("Error deleting user: %v", err)
		b.sendErrorMessage(chatID, "Ошибка удаления пользователя")
		return
	}

	rowsAffected, _ := result.RowsAffected()
	if rowsAffected == 0 {
		b.sendErrorMessage(chatID, "Пользователь не найден")
		return
	}

	msg := tgbotapi.NewMessage(chatID, fmt.Sprintf("✅ Пользователь %s удален", identifier))
	b.API.Send(msg)
}

// Управление розыгрышами
func (b *Bot) handleAdminLottery(chatID int64, args string) {
	parts := strings.Fields(args)
	if len(parts) == 0 {
		b.showLotteryHelp(chatID)
		return
	}

	action := parts[0]
	switch action {
	case "run":
		b.handleManualLottery(chatID)
	case "stats":
		b.handleLotteryStats(chatID)
	case "round":
		if len(parts) < 2 {
			b.sendErrorMessage(chatID, "Использование: /lottery round <номер_раунда>")
			return
		}
		if round, err := strconv.Atoi(parts[1]); err == nil {
			b.handleRoundInfo(chatID, round)
		} else {
			b.sendErrorMessage(chatID, "Неверный номер раунда")
		}
	default:
		b.showLotteryHelp(chatID)
	}
}

func (b *Bot) showLotteryHelp(chatID int64) {
	msg := tgbotapi.NewMessage(chatID, `🎰 *Управление розыгрышами*

Доступные действия:
• /lottery run - запустить внеочередной розыгрыш
• /lottery stats - статистика всех розыгрышей
• /lottery round <номер> - информация о раунде

*Примеры:*
• /lottery run
• /lottery round 19659`)

	msg.ParseMode = "Markdown"
	b.API.Send(msg)
}

// Статистика розыгрышей
func (b *Bot) handleLotteryStats(chatID int64) {
	rows, err := b.DB.Query(`
		SELECT match_round, COUNT(*) as total_matches, 
		       COUNT(*) FILTER (WHERE confirmed = TRUE) as confirmed_matches,
		       MIN(created_at) as round_start
		FROM matches 
		GROUP BY match_round 
		ORDER BY match_round DESC 
		LIMIT 10`)
	if err != nil {
		log.Println("Error getting lottery stats:", err)
		b.sendErrorMessage(chatID, "Ошибка получения статистики розыгрышей")
		return
	}
	defer rows.Close()

	var stats strings.Builder
	stats.WriteString("📊 *Статистика последних 10 розыгрышей:*\n\n")

	for rows.Next() {
		var round, total, confirmed int
		var startTime time.Time
		err := rows.Scan(&round, &total, &confirmed, &startTime)
		if err != nil {
			continue
		}

		percentage := 0.0
		if total > 0 {
			percentage = float64(confirmed) / float64(total) * 100
		}

		stats.WriteString(fmt.Sprintf(
			"🎯 *Раунд %d:*\n"+
				"• Матчей: %d\n"+
				"• Подтверждено: %d (%.1f%%)\n"+
				"• Дата: %s\n\n",
			round, total, confirmed, percentage,
			startTime.Format("2006-01-02"),
		))
	}

	msg := tgbotapi.NewMessage(chatID, stats.String())
	msg.ParseMode = "Markdown"
	b.API.Send(msg)
}

// Информация о раунде
func (b *Bot) handleRoundInfo(chatID int64, round int) {
	// Получаем общую статистику раунда
	var totalMatches, confirmedMatches int
	var roundDate time.Time

	err := b.DB.QueryRow(`
		SELECT COUNT(*), COUNT(*) FILTER (WHERE confirmed = TRUE), MIN(created_at)
		FROM matches WHERE match_round = $1`,
		round,
	).Scan(&totalMatches, &confirmedMatches, &roundDate)
	if err != nil {
		b.sendErrorMessage(chatID, "Раунд не найден")
		return
	}

	percentage := 0.0
	if totalMatches > 0 {
		percentage = float64(confirmedMatches) / float64(totalMatches) * 100
	}

	roundInfo := fmt.Sprintf(`🎯 *Информация о раунде %d*

📅 Дата: %s
🎁 Всего матчей: %d
✅ Подтверждено: %d (%.1f%%)
⏳ Ожидают подтверждения: %d`,
		round, roundDate.Format("2006-01-02"), totalMatches, confirmedMatches,
		percentage, totalMatches-confirmedMatches)

	msg := tgbotapi.NewMessage(chatID, roundInfo)
	msg.ParseMode = "Markdown"
	b.API.Send(msg)
}

func (b *Bot) handleManualLottery(chatID int64) {
	msg := tgbotapi.NewMessage(chatID, "🎰 Запускаю внеочередной розыгрыш...")
	b.API.Send(msg)

	err := b.RunDailyLottery()
	if err != nil {
		b.sendErrorMessage(chatID, fmt.Sprintf("❌ Ошибка розыгрыша: %v", err))
		return
	}

	msg = tgbotapi.NewMessage(chatID, "✅ Внеочередной розыгрыш завершен успешно!")
	b.API.Send(msg)
}

// Рассылка сообщений
func (b *Bot) handleAdminBroadcast(chatID int64, message string) {
	if strings.TrimSpace(message) == "" {
		b.sendErrorMessage(chatID, "Использование: /broadcast <текст сообщения>")
		return
	}

	// Получаем всех активных пользователей
	rows, err := b.DB.Query("SELECT telegram_id, platform_username FROM users WHERE is_active = TRUE")
	if err != nil {
		log.Println("Error getting users for broadcast:", err)
		b.sendErrorMessage(chatID, "Ошибка получения списка пользователей")
		return
	}
	defer rows.Close()

	var users []struct {
		TelegramID int64
		Username   string
	}

	for rows.Next() {
		var user struct {
			TelegramID int64
			Username   string
		}
		if err := rows.Scan(&user.TelegramID, &user.Username); err != nil {
			continue
		}
		users = append(users, user)
	}

	if len(users) == 0 {
		b.sendErrorMessage(chatID, "Нет активных пользователей для рассылки")
		return
	}

	// Подтверждение рассылки
	confirmMsg := fmt.Sprintf("📢 *Подтверди рассылку*\n\nСообщение будет отправлено %d пользователям:\n\n%s", len(users), message)

	msg := tgbotapi.NewMessage(chatID, confirmMsg)
	msg.ParseMode = "Markdown"

	keyboard := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("✅ Отправить", fmt.Sprintf("broadcast_confirm_%d", len(users))),
			tgbotapi.NewInlineKeyboardButtonData("❌ Отмена", "broadcast_cancel"),
		),
	)
	msg.ReplyMarkup = keyboard

	// Сохраняем сообщение для рассылки в состоянии
	_, err = b.DB.Exec(`
		INSERT INTO user_states (telegram_id, current_state, temp_data) 
		VALUES ($1, 'admin_broadcast', $2)
		ON CONFLICT (telegram_id) 
		DO UPDATE SET current_state = 'admin_broadcast', temp_data = $2`,
		chatID, fmt.Sprintf(`{"message": "%s", "users_count": %d}`,
			strings.ReplaceAll(message, `"`, `\"`), len(users)))

	b.API.Send(msg)
}

// Экспорт данных
func (b *Bot) handleAdminExport(chatID int64, dataType string) {
	if dataType == "" {
		dataType = "users"
	}

	switch dataType {
	case "users":
		b.exportUsers(chatID)
	case "matches":
		b.exportMatches(chatID)
	case "stats":
		b.exportStats(chatID)
	default:
		msg := tgbotapi.NewMessage(chatID, `📤 *Экспорт данных*

Доступные типы:
• /export users - экспорт пользователей
• /export matches - экспорт матчей
• /export stats - экспорт статистики`)
		msg.ParseMode = "Markdown"
		b.API.Send(msg)
	}
}

func (b *Bot) exportUsers(chatID int64) {
	rows, err := b.DB.Query(`
		SELECT telegram_id, platform_username, campus_schedule, hobbies, is_active, created_at
		FROM users ORDER BY created_at`)
	if err != nil {
		b.sendErrorMessage(chatID, "Ошибка экспорта пользователей")
		return
	}
	defer rows.Close()

	var export strings.Builder
	export.WriteString("Telegram ID,Username,Schedule,Hobbies,Active,Created\n")

	for rows.Next() {
		var telegramID int64
		var username, schedule, hobbies string
		var isActive bool
		var createdAt time.Time

		err := rows.Scan(&telegramID, &username, &schedule, &hobbies, &isActive, &createdAt)
		if err != nil {
			continue
		}

		export.WriteString(fmt.Sprintf("%d,\"%s\",\"%s\",\"%s\",%t,%s\n",
			telegramID, username, schedule, hobbies, isActive,
			createdAt.Format("2006-01-02 15:04:05")))
	}

	// Отправляем как файл
	document := tgbotapi.NewDocument(chatID, tgbotapi.FileBytes{
		Name:  "users_export.csv",
		Bytes: []byte(export.String()),
	})
	document.Caption = fmt.Sprintf("📊 Экспорт пользователей (%s)", time.Now().Format("2006-01-02 15:04"))
	b.API.Send(document)
}

// Экспорт матчей
func (b *Bot) exportMatches(chatID int64) {
	rows, err := b.DB.Query(`
		SELECT m.match_round, m.created_at, m.confirmed, m.confirmed_at,
		       g.platform_username as giver, r.platform_username as receiver
		FROM matches m
		JOIN users g ON m.giver_user_id = g.id
		JOIN users r ON m.receiver_user_id = r.id
		ORDER BY m.match_round DESC, m.created_at`)
	if err != nil {
		b.sendErrorMessage(chatID, "Ошибка экспорта матчей")
		return
	}
	defer rows.Close()

	var export strings.Builder
	export.WriteString("Round,Created,Confirmed,Confirmed At,Giver,Receiver\n")

	for rows.Next() {
		var round int
		var createdAt time.Time
		var confirmed bool
		var confirmedAt sql.NullTime
		var giver, receiver string

		err := rows.Scan(&round, &createdAt, &confirmed, &confirmedAt, &giver, &receiver)
		if err != nil {
			continue
		}

		confirmedStr := "No"
		confirmedAtStr := ""
		if confirmed {
			confirmedStr = "Yes"
			if confirmedAt.Valid {
				confirmedAtStr = confirmedAt.Time.Format("2006-01-02 15:04:05")
			}
		}

		export.WriteString(fmt.Sprintf("%d,%s,%s,%s,\"%s\",\"%s\"\n",
			round, createdAt.Format("2006-01-02 15:04:05"), confirmedStr,
			confirmedAtStr, giver, receiver))
	}

	document := tgbotapi.NewDocument(chatID, tgbotapi.FileBytes{
		Name:  "matches_export.csv",
		Bytes: []byte(export.String()),
	})
	document.Caption = fmt.Sprintf("📊 Экспорт матчей (%s)", time.Now().Format("2006-01-02 15:04"))
	b.API.Send(document)
}

// Экспорт статистики
func (b *Bot) exportStats(chatID int64) {
	var stats struct {
		TotalUsers       int
		ActiveUsers      int
		TotalMatches     int
		ConfirmedMatches int
		LatestRound      int
	}

	err := b.DB.QueryRow("SELECT * FROM get_bot_stats()").Scan(
		&stats.TotalUsers, &stats.ActiveUsers, &stats.TotalMatches,
		&stats.ConfirmedMatches, &stats.LatestRound,
	)
	if err != nil {
		b.sendErrorMessage(chatID, "Ошибка экспорта статистики")
		return
	}

	// Дополнительная статистика
	var pendingStates, todayRegistrations int
	b.DB.QueryRow("SELECT COUNT(*) FROM user_states").Scan(&pendingStates)
	b.DB.QueryRow("SELECT COUNT(*) FROM users WHERE created_at::date = CURRENT_DATE").Scan(&todayRegistrations)

	statsText := fmt.Sprintf(`📊 Статистика бота - %s

👥 Пользователи:
• Всего: %d
• Активных: %d
• Зарегистрировались сегодня: %d
• В процессе регистрации: %d

🎁 Матчи:
• Всего создано: %d
• Подтверждено: %d
• Текущий раунд: %d`,
		time.Now().Format("2006-01-02 15:04:05"),
		stats.TotalUsers, stats.ActiveUsers, todayRegistrations, pendingStates,
		stats.TotalMatches, stats.ConfirmedMatches, stats.LatestRound,
	)

	document := tgbotapi.NewDocument(chatID, tgbotapi.FileBytes{
		Name:  "stats_export.txt",
		Bytes: []byte(statsText),
	})
	document.Caption = "📊 Экспорт статистики"
	b.API.Send(document)
}

// Очистка старых данных
func (b *Bot) handleAdminCleanup(chatID int64) {
	// Очищаем старые состояния
	result1, err1 := b.DB.Exec("DELETE FROM user_states WHERE updated_at < CURRENT_TIMESTAMP - INTERVAL '24 hours'")

	var cleanedStates int64 = 0
	if err1 == nil {
		cleanedStates, _ = result1.RowsAffected()
	}

	msg := tgbotapi.NewMessage(chatID, fmt.Sprintf(`🧹 *Очистка завершена*

• Удалено старых состояний: %d
• Время очистки: %s`,
		cleanedStates, time.Now().Format("2006-01-02 15:04:05")))

	msg.ParseMode = "Markdown"
	b.API.Send(msg)
}
