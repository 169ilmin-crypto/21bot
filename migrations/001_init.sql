-- Таблица для хранения пользователей
CREATE TABLE IF NOT EXISTS users (
                                     id SERIAL PRIMARY KEY,
                                     telegram_id BIGINT UNIQUE NOT NULL,
                                     platform_username VARCHAR(50) UNIQUE NOT NULL, -- Ник на платформе Школы 21 (уникальный)
    campus_schedule TEXT NOT NULL, -- Время пребывания в кампусе
    hobbies TEXT NOT NULL, -- Хобби и интересы
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
                             is_active BOOLEAN DEFAULT TRUE
                             );

-- Таблица для хранения результатов розыгрыша
CREATE TABLE IF NOT EXISTS matches (
                                       id SERIAL PRIMARY KEY,
                                       match_round INT NOT NULL,
                                       giver_user_id INT REFERENCES users(id) ON DELETE CASCADE NOT NULL, -- Тот, кто дарит
    receiver_user_id INT REFERENCES users(id) ON DELETE CASCADE NOT NULL, -- Тот, кому дарят
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    confirmed BOOLEAN DEFAULT FALSE, -- Подтверждение получения
    confirmed_at TIMESTAMP WITH TIME ZONE,
                                                                                  UNIQUE(match_round, giver_user_id, receiver_user_id) -- Уникальная пара на раунд
    );

-- Таблица для отслеживания состояний регистрации
CREATE TABLE IF NOT EXISTS user_states (
                                           telegram_id BIGINT PRIMARY KEY,
                                           current_state TEXT NOT NULL,
                                           temp_data JSONB DEFAULT '{}'::jsonb,
                                           created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
                                           updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

-- Индексы для оптимизации запросов
CREATE INDEX IF NOT EXISTS idx_users_telegram_id ON users(telegram_id);
CREATE INDEX IF NOT EXISTS idx_users_platform_username ON users(platform_username);
CREATE INDEX IF NOT EXISTS idx_users_active ON users(is_active);

CREATE INDEX IF NOT EXISTS idx_matches_round ON matches(match_round);
CREATE INDEX IF NOT EXISTS idx_matches_giver ON matches(giver_user_id);
CREATE INDEX IF NOT EXISTS idx_matches_receiver ON matches(receiver_user_id);
CREATE INDEX IF NOT EXISTS idx_matches_confirmed ON matches(confirmed);
CREATE INDEX IF NOT EXISTS idx_matches_round_confirmed ON matches(match_round, confirmed);

-- Индекс для быстрой проверки взаимных подарков
CREATE INDEX IF NOT EXISTS idx_matches_round_pair ON matches (match_round, LEAST(giver_user_id, receiver_user_id), GREATEST(giver_user_id, receiver_user_id));

-- Триггер для автоматического обновления updated_at
CREATE OR REPLACE FUNCTION update_updated_at_column()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = CURRENT_TIMESTAMP;
RETURN NEW;
END;
$$ language 'plpgsql';

-- Применяем триггер к таблицам
DROP TRIGGER IF EXISTS update_users_updated_at ON users;
CREATE TRIGGER update_users_updated_at
    BEFORE UPDATE ON users
    FOR EACH ROW
    EXECUTE FUNCTION update_updated_at_column();

DROP TRIGGER IF EXISTS update_user_states_updated_at ON user_states;
CREATE TRIGGER update_user_states_updated_at
    BEFORE UPDATE ON user_states
    FOR EACH ROW
    EXECUTE FUNCTION update_updated_at_column();

-- Триггер для автоматического проставления confirmed_at при подтверждении
CREATE OR REPLACE FUNCTION set_confirmed_at()
RETURNS TRIGGER AS $$
BEGIN
    IF NEW.confirmed = TRUE AND OLD.confirmed = FALSE THEN
        NEW.confirmed_at = CURRENT_TIMESTAMP;
END IF;
RETURN NEW;
END;
$$ language 'plpgsql';

DROP TRIGGER IF EXISTS update_matches_confirmed_at ON matches;
CREATE TRIGGER update_matches_confirmed_at
    BEFORE UPDATE ON matches
    FOR EACH ROW
    EXECUTE FUNCTION set_confirmed_at();

-- Очистка старых неподтвержденных состояний (старше 24 часов)
-- Эту команду можно запускать периодически через cron
CREATE OR REPLACE FUNCTION cleanup_old_states()
RETURNS void AS $$
BEGIN
DELETE FROM user_states
WHERE updated_at < CURRENT_TIMESTAMP - INTERVAL '24 hours';

-- Логирование
RAISE NOTICE 'Cleaned up old user states';
END;
$$ language 'plpgsql';

-- Функция для получения статистики
CREATE OR REPLACE FUNCTION get_bot_stats()
RETURNS TABLE (
    total_users INTEGER,
    active_users INTEGER,
    total_matches INTEGER,
    confirmed_matches INTEGER,
    latest_round INTEGER
) AS $$
BEGIN
RETURN QUERY
SELECT
    (SELECT COUNT(*)::INTEGER FROM users) as total_users,
    (SELECT COUNT(*)::INTEGER FROM users WHERE is_active = TRUE) as active_users,
    (SELECT COUNT(*)::INTEGER FROM matches) as total_matches,
    (SELECT COUNT(*)::INTEGER FROM matches WHERE confirmed = TRUE) as confirmed_matches,
    (SELECT COALESCE(MAX(match_round), 0)::INTEGER FROM matches) as latest_round;
END;
$$ language 'plpgsql';