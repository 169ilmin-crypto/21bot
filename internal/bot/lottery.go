package bot

import (
	"fmt"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"log"
	"math/rand"
	"time"
)

const MAX_RECEIVERS = 3
const MIN_USERS = 4
const MAX_ATTEMPTS = 100

func (b *Bot) RunLottery(round int) error {
	return b.RunDailyLottery()
}

func (b *Bot) RunDailyLottery() error {
	round := int(time.Now().Unix() / 86400) // Уникальный ID раунда на основе дня

	// Получаем всех активных пользователей
	users, err := b.getActiveUsers()
	if err != nil {
		return fmt.Errorf("failed to get active users: %w", err)
	}

	if len(users) < MIN_USERS {
		return fmt.Errorf("need at least %d users, got %d", MIN_USERS, len(users))
	}

	log.Printf("Starting lottery for %d users in round %d", len(users), round)

	// Начинаем транзакцию для атомарности всей операции
	tx, err := b.DB.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	// Перемешиваем пользователей
	shuffled := shuffleUsers(users)

	// Создаем matches с проверкой на взаимность
	totalMatches := 0
	for _, giver := range shuffled {
		receivers := b.findSuitableReceiversImproved(giver, shuffled, round)

		log.Printf("User %s gets %d receivers", giver.PlatformUsername, len(receivers))

		for _, receiver := range receivers {
			err := b.createMatchTx(tx, round, giver.ID, receiver.ID)
			if err != nil {
				log.Printf("Error creating match %s->%s: %v", giver.PlatformUsername, receiver.PlatformUsername, err)
				continue
			}
			totalMatches++
		}
	}
	// 🔥 ДЕАКТИВИРУЕМ ВСЕХ ПОЛЬЗОВАТЕЛЕЙ ПОСЛЕ РОЗЫГРЫША
	_, err = tx.Exec(`UPDATE users SET is_active = FALSE WHERE is_active = TRUE`)
	if err != nil {
		return fmt.Errorf("failed to deactivate users: %w", err)
	}
	log.Printf("Deactivated all users after lottery")

	// Подтверждаем транзакцию
	err = tx.Commit()
	if err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	log.Printf("Created %d matches in total", totalMatches)

	// Отправляем уведомления всем пользователям
	b.notifyUsersAboutLottery(round)

	return nil
}

func (b *Bot) getActiveUsers() ([]User, error) {
	rows, err := b.DB.Query(`
        SELECT id, telegram_id, platform_username, campus_schedule, hobbies
        FROM users 
        WHERE is_active = TRUE
        ORDER BY id`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var users []User
	for rows.Next() {
		var user User
		err := rows.Scan(&user.ID, &user.TelegramID, &user.PlatformUsername, &user.CampusSchedule, &user.Hobbies)
		if err != nil {
			return nil, err
		}
		users = append(users, user)
	}

	return users, nil
}

func shuffleUsers(users []User) []User {
	// Используем современный способ генерации случайных чисел
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))

	shuffled := make([]User, len(users))
	copy(shuffled, users)

	// Алгоритм Фишера-Йетса
	for i := len(shuffled) - 1; i > 0; i-- {
		j := rng.Intn(i + 1)
		shuffled[i], shuffled[j] = shuffled[j], shuffled[i]
	}
	return shuffled
}

// Улучшенный алгоритм поиска подходящих получателей
func (b *Bot) findSuitableReceiversImproved(giver User, users []User, round int) []User {
	var suitable []User
	rng := rand.New(rand.NewSource(time.Now().UnixNano() + int64(giver.ID)))

	// Создаем список всех потенциальных получателей (кроме самого дарителя)
	var candidates []User
	for _, user := range users {
		if user.ID != giver.ID {
			candidates = append(candidates, user)
		}
	}

	// Перемешиваем кандидатов для случайности
	for i := len(candidates) - 1; i > 0; i-- {
		j := rng.Intn(i + 1)
		candidates[i], candidates[j] = candidates[j], candidates[i]
	}

	// Ищем подходящих получателей
	attempts := 0
	for _, candidate := range candidates {
		if len(suitable) >= MAX_RECEIVERS {
			break
		}

		attempts++
		if attempts > MAX_ATTEMPTS {
			log.Printf("Max attempts reached for user %s", giver.PlatformUsername)
			break
		}

		// Проверяем, нет ли уже связи в любую сторону в этом раунде
		if !b.hasAnyConnection(giver.ID, candidate.ID, round) {
			suitable = append(suitable, candidate)
		}
	}

	// Если не набрали нужное количество, добавляем оставшихся принудительно
	// (это лучше, чем оставить пользователя без получателей)
	if len(suitable) < MAX_RECEIVERS {
		for _, candidate := range candidates {
			if len(suitable) >= MAX_RECEIVERS {
				break
			}

			// Проверяем, не добавлен ли уже этот кандидат
			found := false
			for _, s := range suitable {
				if s.ID == candidate.ID {
					found = true
					break
				}
			}

			if !found && candidate.ID != giver.ID {
				suitable = append(suitable, candidate)
			}
		}
	}

	return suitable
}

// Проверка на наличие любых связей между двумя пользователями в данном раунде
func (b *Bot) hasAnyConnection(userID1, userID2, round int) bool {
	var exists bool
	err := b.DB.QueryRow(`
        SELECT EXISTS(
            SELECT 1 FROM matches 
            WHERE match_round = $1 
            AND (
                (giver_user_id = $2 AND receiver_user_id = $3) OR
                (giver_user_id = $3 AND receiver_user_id = $2)
            )
        )`,
		round, userID1, userID2,
	).Scan(&exists)

	return err == nil && exists
}

// Создание match в рамках транзакции
func (b *Bot) createMatchTx(tx interface{}, round, giverID, receiverID int) error {
	// Приводим tx к нужному типу
	if txDB, ok := tx.(interface {
		Exec(query string, args ...interface{}) (interface{}, error)
	}); ok {
		_, err := txDB.Exec(`
            INSERT INTO matches (match_round, giver_user_id, receiver_user_id) 
            VALUES ($1, $2, $3) 
            ON CONFLICT (match_round, giver_user_id, receiver_user_id) DO NOTHING`,
			round, giverID, receiverID,
		)
		return err
	}

	// Fallback на обычное создание
	return b.createMatch(round, giverID, receiverID)
}

func (b *Bot) createMatch(round, giverID, receiverID int) error {
	_, err := b.DB.Exec(`
        INSERT INTO matches (match_round, giver_user_id, receiver_user_id) 
        VALUES ($1, $2, $3) 
        ON CONFLICT (match_round, giver_user_id, receiver_user_id) DO NOTHING`,
		round, giverID, receiverID,
	)
	return err
}

func (b *Bot) notifyUsersAboutLottery(round int) {
	// Получаем всех пользователей, у которых есть новые matches
	rows, err := b.DB.Query(`
        SELECT DISTINCT u.telegram_id, u.platform_username, COUNT(m.id) as matches_count
        FROM matches m
        JOIN users u ON m.giver_user_id = u.id
        WHERE m.match_round = $1 AND m.confirmed = FALSE
        GROUP BY u.telegram_id, u.platform_username`,
		round,
	)
	if err != nil {
		log.Println("Error getting users to notify:", err)
		return
	}
	defer rows.Close()

	notified := 0
	for rows.Next() {
		var telegramID int64
		var username string
		var matchesCount int

		err := rows.Scan(&telegramID, &username, &matchesCount)
		if err != nil {
			log.Println("Error scanning user notification data:", err)
			continue
		}

		msgText := fmt.Sprintf(
			"🎄 *Розыгрыш завершен!*\n\n"+
				"Привет, %s! Ты получил %d новых подопечных для подарков! 🎁\n\n"+
				"Нажми кнопку \"🎯 Статус\" в меню, чтобы увидеть список и подтвердить получение!",
			username, matchesCount,
		)

		msg := tgbotapi.NewMessage(telegramID, msgText)
		msg.ParseMode = "Markdown"

		_, err = b.API.Send(msg)
		if err != nil {
			log.Printf("Failed to send notification to %s (%d): %v", username, telegramID, err)
		} else {
			notified++
		}

		// Небольшая задержка между отправками, чтобы не спамить API
		time.Sleep(50 * time.Millisecond)
	}

	log.Printf("Sent notifications to %d users about round %d", notified, round)
}
