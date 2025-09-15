package bot

import (
	"database/sql"
	"encoding/json"
	"log"
	"strings"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func (b *Bot) HandleUpdate(update tgbotapi.Update) {
	if update.Message != nil {
		b.handleMessage(update.Message)
	} else if update.CallbackQuery != nil {
		b.handleCallbackQuery(update.CallbackQuery)
	}
}

func (b *Bot) handleMessage(message *tgbotapi.Message) {
	if message.IsCommand() {
		b.handleCommand(message)
		return
	}

	userID := message.From.ID
	chatID := message.Chat.ID

	// Обработка кнопок главного меню
	switch message.Text {
	case "🎯 Статус":
		b.handleStatusCommand(chatID, userID)
		return
	case "📝 Обновить данные":
		b.handleUpdateDataCommand(chatID, userID)
		return
	case "ℹ️ О проекте":
		b.handleAboutCommand(chatID)
		return
	case "❓ Помощь":
		b.handleHelpCommand(chatID)
		return
	case "👑 Админ":
		if b.isAdmin(userID) {
			b.showAdminMenu(chatID)
		} else {
			b.sendErrorMessage(chatID, "У вас нет прав администратора")
		}
		return
	}

	var currentState string
	err := b.DB.QueryRow("SELECT current_state FROM user_states WHERE telegram_id = $1", userID).Scan(&currentState)

	if err == sql.ErrNoRows {
		b.sendMainMenu(chatID)
		return
	}

	switch currentState {
	case "waiting_platform_username":
		b.handlePlatformUsername(chatID, userID, message.Text)
	case "waiting_campus_schedule":
		b.handleCampusSchedule(chatID, userID, message.Text)
	case "waiting_hobbies":
		b.handleHobbies(chatID, userID, message.Text)
	default:
		b.sendMainMenu(chatID)
	}
}

func (b *Bot) handleCommand(message *tgbotapi.Message) {
	chatID := message.Chat.ID

	// Сначала проверяем админ команды
	if b.handleAdminCommand(message) {
		return
	}

	switch message.Command() {
	case "start":
		b.handleStartCommand(chatID, message.From.ID)
	case "status":
		b.handleStatusCommand(chatID, message.From.ID)
	default:
		b.sendMainMenu(chatID)
	}
}

func (b *Bot) handleStartCommand(chatID int64, userID int64) {
	// Проверяем, зарегистрирован ли уже пользователь
	var exists bool
	err := b.DB.QueryRow("SELECT EXISTS(SELECT 1 FROM users WHERE telegram_id = $1)", userID).Scan(&exists)
	if err != nil {
		log.Println("Error checking user existence:", err)
		return
	}

	if exists {
		b.sendMainMenu(chatID)
		return
	}

	// Новый пользователь
	welcomeMsg := `🎅 *Добро пожаловать в Тайного Санту Школы 21!*

Это бот для розыгрыша секретного санты для очных учеников сентябрьского интенсива в Школе 21.

*Как это работает:*
1. Ты регистрируешься в системе
2. Каждый вечер в 22:00 проходит розыгрыш
3. Ты получаешь 3-х человек, кому нужно сделать подарки
4. Ты делаешь им крутые сюрпризы!
5. Получаешь подарки от своих сант!

*Важное правило:* Пользователи не дарят подарки друг другу взаимно.

Для начала укажи свой ник на платформе *точно без ошибок*:`

	msg := tgbotapi.NewMessage(chatID, welcomeMsg)
	msg.ParseMode = "Markdown"
	b.API.Send(msg)

	// Сохраняем состояние ожидания ника
	_, err = b.DB.Exec(`
        INSERT INTO user_states (telegram_id, current_state) 
        VALUES ($1, $2) 
        ON CONFLICT (telegram_id) 
        DO UPDATE SET current_state = $2`,
		userID, "waiting_platform_username",
	)
	if err != nil {
		log.Println("Error setting user state:", err)
	}
}

func (b *Bot) handlePlatformUsername(chatID int64, userID int64, username string) {
	// Валидация ника
	username = strings.TrimSpace(username)
	if len(username) == 0 || len(username) > 50 {
		msg := tgbotapi.NewMessage(chatID, "❌ Ник не может быть пустым или длиннее 50 символов. Попробуй еще раз:")
		b.API.Send(msg)
		return
	}

	// Проверяем, не занят ли уже этот ник
	var exists bool
	err := b.DB.QueryRow("SELECT EXISTS(SELECT 1 FROM users WHERE platform_username = $1)", username).Scan(&exists)
	if err != nil {
		log.Println("Error checking username uniqueness:", err)
		return
	}

	if exists {
		msg := tgbotapi.NewMessage(chatID, "❌ Этот ник уже зарегистрирован. Укажи точный ник со своего профиля:")
		b.API.Send(msg)
		return
	}

	// Сохраняем ник во временные данные
	_, err = b.DB.Exec(`
        UPDATE user_states 
        SET temp_data = jsonb_set(
            COALESCE(temp_data, '{}'::jsonb), 
            '{platform_username}', 
            to_jsonb($1::text)
        ) 
        WHERE telegram_id = $2`,
		username, userID,
	)
	if err != nil {
		log.Println("Error saving platform username:", err)
		return
	}

	msg := tgbotapi.NewMessage(chatID, `📅 *Отлично! Теперь расскажи о своем обычном времени пребывания в кампусе:*

Например:
• "Пн-Пт с 9:00 до 18:00"
• "Учусь во вторую смену, обычно с 14:00 до 22:00"
• "Чаще всего в кампусе по вечерам после 19:00"`)
	msg.ParseMode = "Markdown"
	b.API.Send(msg)

	// Меняем состояние
	_, err = b.DB.Exec(`
        UPDATE user_states SET current_state = $1 WHERE telegram_id = $2`,
		"waiting_campus_schedule", userID,
	)
	if err != nil {
		log.Println("Error updating state:", err)
	}
}

func (b *Bot) handleCampusSchedule(chatID int64, userID int64, schedule string) {
	// Валидация расписания
	schedule = strings.TrimSpace(schedule)
	if len(schedule) == 0 || len(schedule) > 500 {
		msg := tgbotapi.NewMessage(chatID, "❌ Расписание не может быть пустым или длиннее 500 символов. Попробуй еще раз:")
		b.API.Send(msg)
		return
	}

	// Сохраняем расписание
	_, err := b.DB.Exec(`
        UPDATE user_states 
        SET temp_data = jsonb_set(
            temp_data, 
            '{campus_schedule}', 
            to_jsonb($1::text)
        ) 
        WHERE telegram_id = $2`,
		schedule, userID,
	)
	if err != nil {
		log.Println("Error saving campus schedule:", err)
		return
	}

	msg := tgbotapi.NewMessage(chatID, `🎨 *Прекрасно! Теперь расскажи о своих хобби и интересах:*

Что тебе нравится? Чем увлекаешься? Что бы ты хотел получить в подарок?

Например:
• "Люблю читать фантастику, коллекционирую значки"
• "Увлекаюсь настольными играми, программированием на Go"
• "Обожаю кофе, сладости, технологичные гаджеты"`)
	msg.ParseMode = "Markdown"
	b.API.Send(msg)

	// Меняем состояние
	_, err = b.DB.Exec(`
        UPDATE user_states SET current_state = $1 WHERE telegram_id = $2`,
		"waiting_hobbies", userID,
	)
	if err != nil {
		log.Println("Error updating state:", err)
	}
}

func (b *Bot) handleHobbies(chatID int64, userID int64, hobbies string) {
	// Валидация хобби
	hobbies = strings.TrimSpace(hobbies)
	if len(hobbies) == 0 || len(hobbies) > 1000 {
		msg := tgbotapi.NewMessage(chatID, "❌ Описание хобби не может быть пустым или длиннее 1000 символов. Попробуй еще раз:")
		b.API.Send(msg)
		return
	}

	// Получаем временные данные
	var tempDataStr string
	err := b.DB.QueryRow(`
        SELECT temp_data::text 
        FROM user_states 
        WHERE telegram_id = $1`,
		userID,
	).Scan(&tempDataStr)
	if err != nil {
		log.Println("Error getting temp data:", err)
		b.sendErrorMessage(chatID, "Произошла ошибка. Попробуй начать регистрацию заново с /start")
		return
	}

	// Парсим JSON с временными данными
	var tempData map[string]interface{}
	err = json.Unmarshal([]byte(tempDataStr), &tempData)
	if err != nil {
		log.Println("Error parsing temp data JSON:", err)
		b.sendErrorMessage(chatID, "Произошла ошибка. Попробуй начать регистрацию заново с /start")
		return
	}

	// Извлекаем данные
	platformUsername, ok := tempData["platform_username"].(string)
	if !ok {
		log.Println("Platform username not found in temp data")
		b.sendErrorMessage(chatID, "Произошла ошибка. Попробуй начать регистрацию заново с /start")
		return
	}

	campusSchedule, ok := tempData["campus_schedule"].(string)
	if !ok {
		log.Println("Campus schedule not found in temp data")
		b.sendErrorMessage(chatID, "Произошла ошибка. Попробуй начать регистрацию заново с /start")
		return
	}

	// Используем транзакцию для атомарного сохранения
	tx, err := b.DB.Begin()
	if err != nil {
		log.Println("Error starting transaction:", err)
		b.sendErrorMessage(chatID, "Произошла ошибка при сохранении данных")
		return
	}
	defer tx.Rollback()

	// Проверяем, существует ли пользователь
	var userExists bool
	err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM users WHERE telegram_id = $1)", userID).Scan(&userExists)
	if err != nil {
		log.Println("Error checking user existence:", err)
		b.sendErrorMessage(chatID, "Произошла ошибка при проверке данных")
		return
	}

	if userExists {
		// ОБНОВЛЯЕМ существующего пользователя
		_, err = tx.Exec(`
            UPDATE users 
            SET platform_username = $1, campus_schedule = $2, hobbies = $3, updated_at = CURRENT_TIMESTAMP
            WHERE telegram_id = $4`,
			platformUsername, campusSchedule, hobbies, userID,
		)
		if err != nil {
			log.Println("Error updating user:", err)
			b.sendErrorMessage(chatID, "Произошла ошибка при обновлении данных")
			return
		}
		log.Printf("User %d updated successfully", userID)
	} else {
		// СОЗДАЕМ нового пользователя (для первоначальной регистрации)
		_, err = tx.Exec(`
            INSERT INTO users (telegram_id, platform_username, campus_schedule, hobbies) 
            VALUES ($1, $2, $3, $4)`,
			userID, platformUsername, campusSchedule, hobbies,
		)
		if err != nil {
			log.Println("Error saving user:", err)
			b.sendErrorMessage(chatID, "Произошла ошибка при сохранении данных")
			return
		}
		log.Printf("User %d created successfully", userID)
	}

	// Удаляем временные данные
	_, err = tx.Exec(`
        DELETE FROM user_states WHERE telegram_id = $1`,
		userID,
	)
	if err != nil {
		log.Println("Error deleting temp state:", err)
		b.sendErrorMessage(chatID, "Произошла ошибка при очистке временных данных")
		return
	}

	// Подтверждаем транзакцию
	err = tx.Commit()
	if err != nil {
		log.Println("Error committing transaction:", err)
		b.sendErrorMessage(chatID, "Произошла ошибка при сохранении данных")
		return
	}

	msg := tgbotapi.NewMessage(chatID, `✅ *Данные успешно обновлены!*

🎄 Твоя информация в системе актуальна!

Розыгрыш сант проходит каждый вечер в 22:00. Следи за уведомлениями!`)
	msg.ParseMode = "Markdown"
	b.API.Send(msg)

	// Показываем главное меню
	b.sendMainMenu(chatID)
}

func (b *Bot) handleUpdateDataCommand(chatID int64, userID int64) {
	// Проверяем, зарегистрирован ли пользователь
	var exists bool
	err := b.DB.QueryRow("SELECT EXISTS(SELECT 1 FROM users WHERE telegram_id = $1)", userID).Scan(&exists)
	if err != nil {
		log.Println("Error checking user existence:", err)
		return
	}

	if !exists {
		msg := tgbotapi.NewMessage(chatID, "❌ Ты еще не зарегистрирован! Нажми /start для регистрации.")
		b.API.Send(msg)
		return
	}

	msg := tgbotapi.NewMessage(chatID, `📝 *Обновление данных*

Для обновления твоих данных нужно пройти регистрацию заново.

⚠️ *Внимание:* Если у тебя есть активные матчи (назначенные получатели подарков), они будут сохранены.

Начать обновление данных?`)
	msg.ParseMode = "Markdown"

	keyboard := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("✅ Да, обновить", "update_confirm"),
			tgbotapi.NewInlineKeyboardButtonData("❌ Отмена", "update_cancel"),
		),
	)
	msg.ReplyMarkup = keyboard
	b.API.Send(msg)
}

func (b *Bot) handleAboutCommand(chatID int64) {
	msg := tgbotapi.NewMessage(chatID, `ℹ️ *О проекте "Тайный Санта Школы 21"*

🎅 Это бот для организации обмена подарками между очными учениками сентябрьского интенсива.

*Как это работает:*
• Каждый день в 22:00 проходит автоматический розыгрыш
• Каждый участник получает список из 3-х человек для подарков
• Алгоритм исключает взаимные подарки (A→B и B→A одновременно)
• Подарки могут быть символическими - главное внимание и забота

*Правила:*
• Участвуют только очные ученики интенсива
• Один аккаунт Telegram = один участник
• Подтверждай получение списков вовремя
• Будь креативным в подарках!

Удачи! 🎁`)
	msg.ParseMode = "Markdown"
	b.API.Send(msg)
}

func (b *Bot) handleHelpCommand(chatID int64) {
	userID := chatID // В данном случае chatID = userID для приватных чатов

	helpMsg := `❓ *Помощь*

*Основные команды:*
• /start - Регистрация в системе
• /status - Посмотреть статус и список получателей

*Кнопки меню:*
• 🎯 Статус - Твои текущие назначения
• 📝 Обновить данные - Изменить информацию о себе
• ℹ️ О проекте - Информация о боте
• ❓ Помощь - Это сообщение`

	// Добавляем админские команды, если пользователь админ
	if b.isAdmin(userID) {
		helpMsg += `

*👑 Админ команды:*
• /admin - Админ панель
• /stats - Статистика системы
• /users list - Список пользователей
• /lottery run - Запуск розыгрыша
• /broadcast - Рассылка сообщений
• /export - Экспорт данных
• /cleanup - Очистка данных`
	}

	helpMsg += `

*Проблемы?*
Если что-то работает не так, попробуй:
1. Перезапустить бот командой /start
2. Убедиться, что ты указал правильный ник с платформы
3. Проверить, что ты подтвердил получение списка

Розыгрыш проходит автоматически в 22:00 каждый день! 🎄`

	msg := tgbotapi.NewMessage(chatID, helpMsg)
	msg.ParseMode = "Markdown"
	b.API.Send(msg)
}

func (b *Bot) sendMainMenu(chatID int64) {
	msg := tgbotapi.NewMessage(chatID, "🎅 *Главное меню Тайного Санты*")
	msg.ParseMode = "Markdown"

	keyboard := tgbotapi.NewReplyKeyboard(
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton("🎯 Статус"),
			tgbotapi.NewKeyboardButton("📝 Обновить данные"),
		),
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton("ℹ️ О проекте"),
			tgbotapi.NewKeyboardButton("❓ Помощь"),
		),
	)
	keyboard.ResizeKeyboard = true
	msg.ReplyMarkup = keyboard

	b.API.Send(msg)
}

func (b *Bot) sendErrorMessage(chatID int64, text string) {
	msg := tgbotapi.NewMessage(chatID, "❌ "+text)
	b.API.Send(msg)
}
