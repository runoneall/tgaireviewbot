package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	_ "github.com/joho/godotenv/autoload"
)

var (
	bot_token          string
	ignore_char_length int
	dev_mode           bool
)

func main() {
	defer func() {
		if err := recover(); err != nil {
			log.Fatal(err)
		}
	}()

	readenv()
	startbot()
}

func readenv() {
	var err error

	env_bot_token := os.Getenv("bot_token")
	if env_bot_token == "" {
		panic("bot_token required")
	}

	bot_token = env_bot_token

	env_ignore_char_length := os.Getenv("ignore_char_length")
	ignore_char_length, err = strconv.Atoi(env_ignore_char_length)
	if err != nil {
		panic(err)
	}

	env_dev_mode := os.Getenv("dev_mode")
	dev_mode = env_dev_mode != ""
}

func startbot() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	b, err := bot.New(bot_token, bot.WithDefaultHandler(handler))
	if err != nil {
		panic(err)
	}

	b.Start(ctx)
}

func handler(ctx context.Context, b *bot.Bot, update *models.Update) {
	if update == nil {
		return
	}

	message := update.Message
	if message == nil {
		message = update.EditedMessage

		if message == nil {
			return
		}
	}

	chat := message.Chat

	if !dev_mode {
		if chat.Type != models.ChatTypeGroup && chat.Type != models.ChatTypeSupergroup {
			return
		}
	}

	if len(message.Text) <= ignore_char_length {
		return
	}

	fmt.Println(chat.Type, chat.ID, message.ID, message.Text)
}
