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
	env_bot_token          = os.Getenv("bot_token")
	env_ignore_char_length = os.Getenv("ignore_char_length")
)

func main() {
	if _, err := strconv.Atoi(env_ignore_char_length); err != nil {
		log.Fatalln(err)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	b, err := bot.New(env_bot_token, bot.WithDefaultHandler(handler))
	if err != nil {
		log.Fatalln(err)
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

	ignore_char_length, _ := strconv.Atoi(env_ignore_char_length)
	if len(message.Text) <= ignore_char_length {
		return
	}

	chat := message.Chat
	if chat.Type != models.ChatTypeGroup && chat.Type != models.ChatTypeSupergroup {
		return
	}

	fmt.Println(chat.Type, chat.ID, message.Text)
}
