package bot

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func (b *Bot) handleStatusCommand(chatID int64, userID int64) {
	// Сначала проверяем, зарегистрирован ли пользователь
	var userExists bool
	var platformUsername string
	err := b.DB.QueryRow(`
		SELECT EXISTS(SELECT 1 FROM users WHERE telegram_id = $1), 
		       COALESCE((SELECT platform_username FROM users WHERE telegram_id = $1), '')
		`, userID).Scan(&userExists, &platformUsername)

	if err != nil {
		log.Println("Error checking user registration:", err)
		b.sendErrorMessage(chatID, "Произошла ошибка при проверке статуса")
		return
	}

	if !userExists {
		msg := tgbotapi.NewMessage(chatID,
			"❌ *Ты еще не зарегистрирован в системе!*\n\n"+
				"Нажми /start чтобы пройти регистрацию и участвовать в розыгрыше Тайного Санты! 🎅")
		msg.ParseMode = "Markdown"
		b.API.Send(msg)
		return
	}

	// Получаем информацию о пользователе
	var campusSchedule, hobbies string
	var isActive bool
	err = b.DB.QueryRow(`
		SELECT campus_schedule, hobbies, is_active 
		FROM users WHERE telegram_id = $1`,
		userID,
	).Scan(&campusSchedule, &hobbies, &isActive)

	if err != nil {
		log.Println("Error getting user info:", err)
		b.sendErrorMessage(chatID, "Произошла ошибка при получении информации о пользователе")
		return
	}

	// Проверяем, есть ли у пользователя неподтвержденные matches
	var unconfirmedCount int
	err = b.DB.QueryRow(`
        SELECT COUNT(*) 
        FROM matches m
        JOIN users u ON m.giver_user_id = u.id
        WHERE u.telegram_id = $1 AND m.confirmed = FALSE`,
		userID,
	).Scan(&unconfirmedCount)

	if err != nil {
		log.Println("Error checking unconfirmed matches:", err)
		b.sendErrorMessage(chatID, "Произошла ошибка при проверке матчей")
		return
	}

	// Проверяем общее количество активных matches (включая подтвержденные)
	var totalActiveMatches int
	err = b.DB.QueryRow(`
        SELECT COUNT(*) 
        FROM matches m
        JOIN users u ON m.giver_user_id = u.id
        WHERE u.telegram_id = $1`,
		userID,
	).Scan(&totalActiveMatches)

	if err != nil {
		log.Println("Error checking total matches:", err)
		totalActiveMatches = 0
	}

	// Формируем базовое сообщение о статусе
	statusMsg := fmt.Sprintf("📊 *Твой статус:*\n\n"+
		"👤 *Ник:* %s\n"+
		"📅 *Расписание:* %s\n"+
		"🎨 *Интересы:* %s\n"+
		"📍 *Статус:* %s\n\n",
		platformUsername,
		campusSchedule,
		hobbies,
		func() string {
			if isActive {
				return "✅ Активен"
			}
			return "❌ Неактивен"
		}(),
	)

	if unconfirmedCount == 0 && totalActiveMatches == 0 {
		statusMsg += "🎁 *Задания:* Пока нет активных заданий\n\n" +
			"Розыгрыш проходит каждый день в 22:00. Следи за обновлениями! 🎄"

		msg := tgbotapi.NewMessage(chatID, statusMsg)
		msg.ParseMode = "Markdown"
		b.API.Send(msg)
		return
	}

	if unconfirmedCount > 0 {
		// Есть неподтвержденные matches - показываем их с кнопкой подтверждения
		b.showUnconfirmedMatches(chatID, userID, statusMsg)
	} else {
		// Все matches подтверждены - показываем их без кнопки
		b.showConfirmedMatches(chatID, userID, statusMsg)
	}
}

func (b *Bot) showUnconfirmedMatches(chatID int64, userID int64, baseStatus string) {
	// Получаем неподтвержденные matches
	rows, err := b.DB.Query(`
        SELECT r.platform_username, r.campus_schedule, r.hobbies, m.id, m.match_round
        FROM matches m
        JOIN users g ON m.giver_user_id = g.id
        JOIN users r ON m.receiver_user_id = r.id
        WHERE g.telegram_id = $1 AND m.confirmed = FALSE
        ORDER BY m.id`,
		userID,
	)
	if err != nil {
		log.Println("Error getting unconfirmed matches:", err)
		b.sendErrorMessage(chatID, "Произошла ошибка при получении списка получателей")
		return
	}
	defer rows.Close()

	var messageText strings.Builder
	messageText.WriteString(baseStatus)
	messageText.WriteString("🎅 *Твои новые подопечные для подарков:*\n\n")

	var matchIDs []int64
	matchCount := 0

	for rows.Next() {
		var username, schedule, hobbies string
		var matchID int64
		var round int
		err := rows.Scan(&username, &schedule, &hobbies, &matchID, &round)
		if err != nil {
			log.Println("Error scanning unconfirmed match:", err)
			continue
		}

		matchIDs = append(matchIDs, matchID)
		matchCount++

		messageText.WriteString(fmt.Sprintf(
			"🎁 **Получатель %d:**\n"+
				"👤 [%s](https://platform.21-school.ru/profile/%s)\n"+
				"📅 %s\n"+
				"🎨 %s\n\n",
			matchCount, username, username, schedule, hobbies,
		))
	}

	if matchCount == 0 {
		messageText.WriteString("Нет неподтвержденных заданий.\n")
	} else {
		messageText.WriteString("⚠️ **Подтверди получение списка, чтобы мы знали, что ты взял на себя эту миссию!**")
	}

	msg := tgbotapi.NewMessage(chatID, messageText.String())
	msg.ParseMode = "Markdown"
	msg.DisableWebPagePreview = true

	// Создаем кнопку подтверждения если есть неподтвержденные matches
	if len(matchIDs) > 0 {
		confirmBtn := tgbotapi.NewInlineKeyboardButtonData(
			fmt.Sprintf("✅ Подтверждаю получение (%d)", len(matchIDs)),
			fmt.Sprintf("confirm_all_%d", userID),
		)
		keyboard := tgbotapi.NewInlineKeyboardMarkup(
			tgbotapi.NewInlineKeyboardRow(confirmBtn),
		)
		msg.ReplyMarkup = keyboard
	}

	b.API.Send(msg)
}

func (b *Bot) showConfirmedMatches(chatID int64, userID int64, baseStatus string) {
	// Получаем все активные matches (подтвержденные)
	rows, err := b.DB.Query(`
        SELECT r.platform_username, r.campus_schedule, r.hobbies, m.match_round
        FROM matches m
        JOIN users g ON m.giver_user_id = g.id
        JOIN users r ON m.receiver_user_id = r.id
        WHERE g.telegram_id = $1 AND m.confirmed = TRUE
        ORDER BY m.match_round DESC, m.id`,
		userID,
	)
	if err != nil {
		log.Println("Error getting confirmed matches:", err)
		b.sendErrorMessage(chatID, "Произошла ошибка при получении списка получателей")
		return
	}
	defer rows.Close()

	var messageText strings.Builder
	messageText.WriteString(baseStatus)
	messageText.WriteString("🎁 *Твои текущие задания:*\n\n")

	matchCount := 0
	currentRound := -1

	for rows.Next() {
		var username, schedule, hobbies string
		var round int
		err := rows.Scan(&username, &schedule, &hobbies, &round)
		if err != nil {
			log.Println("Error scanning confirmed match:", err)
			continue
		}

		if round != currentRound {
			if currentRound != -1 {
				messageText.WriteString("\n")
			}
			currentRound = round
		}

		matchCount++
		messageText.WriteString(fmt.Sprintf(
			"🎁 **Получатель %d:**\n"+
				"👤 [%s](https://platform.21-school.ru/profile/%s)\n"+
				"📅 %s\n"+
				"🎨 %s\n\n",
			matchCount, username, username, schedule, hobbies,
		))
	}

	if matchCount == 0 {
		messageText.WriteString("Пока нет активных заданий.\n\n")
		messageText.WriteString("Розыгрыш проходит каждый день в 22:00! 🎄")
	} else {
		messageText.WriteString("✅ *Все задания подтверждены!*\n")
		messageText.WriteString("Не забудь порадовать своих получателей крутыми подарками! 🎅")
	}

	msg := tgbotapi.NewMessage(chatID, messageText.String())
	msg.ParseMode = "Markdown"
	msg.DisableWebPagePreview = true
	b.API.Send(msg)
}

func (b *Bot) handleCallbackQuery(query *tgbotapi.CallbackQuery) {
	defer func() {
		// Всегда отвечаем на callback чтобы убрать "часики" у кнопки
		callback := tgbotapi.NewCallback(query.ID, "")
		b.API.Send(callback)
	}()

	switch {
	case strings.HasPrefix(query.Data, "confirm_all_"):
		b.handleBulkConfirmation(query)
	case strings.HasPrefix(query.Data, "confirm_"):
		b.handleSingleConfirmation(query)
	case query.Data == "update_confirm":
		b.handleUpdateConfirm(query)
	case query.Data == "update_cancel":
		b.handleUpdateCancel(query)
	case strings.HasPrefix(query.Data, "broadcast_"):
		b.handleBroadcastCallback(query)
	default:
		log.Printf("Unknown callback data: %s", query.Data)
	}
}

func (b *Bot) handleBulkConfirmation(query *tgbotapi.CallbackQuery) {
	// Извлекаем userID из callback data
	var telegramID int64
	_, err := fmt.Sscanf(query.Data, "confirm_all_%d", &telegramID)
	if err != nil {
		log.Println("Error parsing telegram ID:", err)
		return
	}

	// Проверяем, что пользователь подтверждает свои собственные matches
	if query.From.ID != telegramID {
		msg := tgbotapi.NewMessage(query.Message.Chat.ID, "❌ Ошибка авторизации")
		b.API.Send(msg)
		return
	}

	// Используем транзакцию для атомарности
	tx, err := b.DB.Begin()
	if err != nil {
		log.Println("Error starting transaction:", err)
		b.sendErrorMessage(query.Message.Chat.ID, "Произошла ошибка при подтверждении")
		return
	}
	defer tx.Rollback()

	// Подтверждаем все неподтвержденные matches пользователя
	result, err := tx.Exec(`
        UPDATE matches SET confirmed = TRUE 
        WHERE giver_user_id IN (
            SELECT id FROM users WHERE telegram_id = $1
        ) AND confirmed = FALSE`,
		telegramID,
	)
	if err != nil {
		log.Println("Error confirming matches:", err)
		b.sendErrorMessage(query.Message.Chat.ID, "Произошла ошибка при подтверждении")
		return
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		log.Println("Error getting rows affected:", err)
	}

	err = tx.Commit()
	if err != nil {
		log.Println("Error committing transaction:", err)
		b.sendErrorMessage(query.Message.Chat.ID, "Произошла ошибка при сохранении подтверждения")
		return
	}

	msg := tgbotapi.NewMessage(query.Message.Chat.ID,
		fmt.Sprintf("✅ *Отлично! Ты подтвердил получение всех заданий!*\n\n"+
			"Подтверждено заданий: %d\n\n"+
			"Теперь ты официально стал Тайным Сантой для этих участников! 🎅\n\n"+
			"Не забудь порадовать их крутыми подарками! 🎁", rowsAffected))
	msg.ParseMode = "Markdown"
	b.API.Send(msg)
}

func (b *Bot) handleSingleConfirmation(query *tgbotapi.CallbackQuery) {
	// Извлекаем ID match из callback data (для обратной совместимости)
	var matchID int64
	_, err := fmt.Sscanf(query.Data, "confirm_%d", &matchID)
	if err != nil {
		log.Println("Error parsing match ID:", err)
		return
	}

	// Отмечаем подтверждение
	_, err = b.DB.Exec(`
        UPDATE matches SET confirmed = TRUE WHERE id = $1`,
		matchID,
	)
	if err != nil {
		log.Println("Error confirming match:", err)
		b.sendErrorMessage(query.Message.Chat.ID, "Произошла ошибка при подтверждении")
		return
	}

	msg := tgbotapi.NewMessage(query.Message.Chat.ID,
		"✅ *Отлично! Ты подтвердил получение задания!*\n\n"+
			"Теперь ты официально стал Тайным Сантой для этого участника! 🎅\n\n"+
			"Не забудь порадовать его крутым подарком! 🎁")
	msg.ParseMode = "Markdown"
	b.API.Send(msg)
}

func (b *Bot) handleUpdateConfirm(query *tgbotapi.CallbackQuery) {
	userID := query.From.ID

	//// Деактивируем старые данные пользователя, но оставляем matches
	//_, err := b.DB.Exec(`
	//	UPDATE users SET is_active = FALSE WHERE telegram_id = $1`,
	//	userID,
	//)
	//if err != nil {
	//	log.Println("Error deactivating user:", err)
	//	b.sendErrorMessage(query.Message.Chat.ID, "Произошла ошибка при обновлении данных")
	//	return
	//}

	msg := tgbotapi.NewMessage(query.Message.Chat.ID,
		"🔄 *Начинаем обновление данных...*\n\n"+
			"Укажи свой ник на платформе *точно без ошибок*:")
	msg.ParseMode = "Markdown"
	b.API.Send(msg)

	// Устанавливаем состояние ожидания ника
	_, err := b.DB.Exec(`
        INSERT INTO user_states (telegram_id, current_state) 
        VALUES ($1, $2) 
        ON CONFLICT (telegram_id) 
        DO UPDATE SET current_state = $2, temp_data = '{}'::jsonb`,
		userID, "waiting_platform_username",
	)
	if err != nil {
		log.Println("Error setting update state:", err)
	}
}

func (b *Bot) handleUpdateCancel(query *tgbotapi.CallbackQuery) {
	msg := tgbotapi.NewMessage(query.Message.Chat.ID, "❌ Обновление данных отменено.")
	b.API.Send(msg)
}

// Обработка callback'ов рассылки
func (b *Bot) handleBroadcastCallback(query *tgbotapi.CallbackQuery) {
	if !b.isAdmin(query.From.ID) {
		return
	}

	chatID := query.Message.Chat.ID

	switch query.Data {
	case "broadcast_cancel":
		// Удаляем состояние рассылки
		b.DB.Exec("DELETE FROM user_states WHERE telegram_id = $1", chatID)
		msg := tgbotapi.NewMessage(chatID, "❌ Рассылка отменена")
		b.API.Send(msg)

	default:
		if strings.HasPrefix(query.Data, "broadcast_confirm_") {
			b.executeBroadcast(chatID)
		}
	}
}

// Выполнение рассылки
func (b *Bot) executeBroadcast(adminChatID int64) {
	// Получаем данные рассылки из состояния
	var tempDataStr string
	err := b.DB.QueryRow("SELECT temp_data::text FROM user_states WHERE telegram_id = $1 AND current_state = 'admin_broadcast'", adminChatID).Scan(&tempDataStr)
	if err != nil {
		b.sendErrorMessage(adminChatID, "Ошибка получения данных рассылки")
		return
	}

	// Парсим JSON для получения сообщения
	var broadcastData map[string]interface{}
	err = json.Unmarshal([]byte(tempDataStr), &broadcastData)
	if err != nil {
		b.sendErrorMessage(adminChatID, "Ошибка парсинга данных рассылки")
		return
	}

	message, ok := broadcastData["message"].(string)
	if !ok || message == "" {
		b.sendErrorMessage(adminChatID, "Сообщение для рассылки не найдено")
		return
	}

	// Получаем всех активных пользователей
	rows, err := b.DB.Query("SELECT telegram_id, platform_username FROM users WHERE is_active = TRUE")
	if err != nil {
		b.sendErrorMessage(adminChatID, "Ошибка получения списка пользователей")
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
		b.sendErrorMessage(adminChatID, "Нет активных пользователей для рассылки")
		return
	}

	// Отправляем сообщение и сохраняем его ID
	sentMsg, err := b.API.Send(tgbotapi.NewMessage(adminChatID,
		fmt.Sprintf("📢 Начинаю рассылку %d пользователям...", len(users))))
	if err != nil {
		log.Printf("Error sending progress message: %v", err)
		return
	}

	// Сохраняем ID сообщения для последующего редактирования
	progressMessageID := sentMsg.MessageID

	successCount := 0
	errorCount := 0

	// Отправляем сообщения с задержкой
	for i, user := range users {
		broadcastMsg := tgbotapi.NewMessage(user.TelegramID, fmt.Sprintf("📢 *Сообщение от администрации*\n\n%s", message))
		broadcastMsg.ParseMode = "Markdown"

		_, err := b.API.Send(broadcastMsg)
		if err != nil {
			log.Printf("Failed to send broadcast to %s (%d): %v", user.Username, user.TelegramID, err)
			errorCount++
		} else {
			successCount++
		}

		// Обновляем прогресс каждые 10 сообщений
		if (i+1)%10 == 0 || i == len(users)-1 {
			progress := fmt.Sprintf("📊 Прогресс рассылки: %d/%d (успешно: %d, ошибок: %d)",
				i+1, len(users), successCount, errorCount)
			editMsg := tgbotapi.NewEditMessageText(adminChatID, progressMessageID, progress)
			b.API.Send(editMsg)
		}

		// Задержка между отправками чтобы не нарушить rate limit
		if i < len(users)-1 {
			time.Sleep(100 * time.Millisecond)
		}
	}

	// Финальный отчет
	finalReport := fmt.Sprintf(`✅ *Рассылка завершена!*

📊 *Статистика:*
• Всего пользователей: %d
• Успешно отправлено: %d
• Ошибок: %d
• Время завершения: %s`,
		len(users), successCount, errorCount, time.Now().Format("15:04:05"))

	finalMsg := tgbotapi.NewMessage(adminChatID, finalReport)
	finalMsg.ParseMode = "Markdown"
	b.API.Send(finalMsg)

	// Удаляем состояние рассылки
	b.DB.Exec("DELETE FROM user_states WHERE telegram_id = $1", adminChatID)
}
