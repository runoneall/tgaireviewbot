package main

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"text/template"
	"time"
	"unicode/utf8"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	_ "github.com/joho/godotenv/autoload"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/responses"
)

//go:embed prompt.md
var prompt string

var (
	bot_token          string
	ignore_char_length int
	dev_mode           bool
	max_thread         int
	openai_baseurl     string
	openai_apikey      string
	ai_model           string
	max_retry          int
)

var (
	verifypool chan func()
	commitpool chan func()
	aiclient   openai.Client
	prompttpl  *template.Template
)

func main() {
	defer func() {
		if err := recover(); err != nil {
			log.Fatal(err)
		}
	}()

	readenv()
	go verifier()
	go commiter()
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

	env_max_thread := os.Getenv("max_thread")
	max_thread, err = strconv.Atoi(env_max_thread)
	if err != nil {
		panic(err)
	}

	verifypool = make(chan func(), max_thread)
	commitpool = make(chan func(), max_thread)

	env_openai_baseurl := os.Getenv("openai_baseurl")
	if env_openai_baseurl == "" {
		panic("openai_baseurl required")
	}

	openai_baseurl = env_openai_baseurl

	env_openai_apikey := os.Getenv("openai_apikey")
	if env_openai_apikey == "" {
		panic("openai_apikey required")
	}

	openai_apikey = env_openai_apikey

	env_ai_model := os.Getenv("ai_model")
	if env_ai_model == "" {
		panic("ai_model required")
	}

	ai_model = env_ai_model

	aiclient = openai.NewClient(
		option.WithBaseURL(openai_baseurl),
		option.WithAPIKey(openai_apikey),
	)

	env_max_retry := os.Getenv("max_retry")
	max_retry, err = strconv.Atoi(env_max_retry)
	if err != nil {
		panic(err)
	}

	prompttpl, err = template.New("prompt").Parse(prompt)
	if err != nil {
		panic(err)
	}
}

func verifier() {
	var wg sync.WaitGroup
	wg.Add(max_thread)

	for range max_thread {
		go func() {
			defer wg.Done()

			for f := range verifypool {
				f()
			}
		}()
	}

	wg.Wait()
}

func commiter() {
	for f := range commitpool {
		f()
	}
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

	if utf8.RuneCountInString(message.Text) <= ignore_char_length {
		return
	}

	verifypool <- func() {
		var buf bytes.Buffer
		prompttpl.Execute(&buf, map[string]string{
			"MESSAGE": message.Text,
		})

		var resp *responses.Response
		for i := range max_retry {
			i++
			var err error

			resp, err = aiclient.Responses.New(ctx, responses.ResponseNewParams{
				Model: ai_model,
				Input: responses.ResponseNewParamsInputUnion{
					OfString: openai.String(buf.String()),
				},
			})

			if err != nil {
				if i < max_retry {
					time.Sleep(time.Duration(i) * time.Second)
					continue
				}

				log.Println("upstream error:", err, "(max", max_retry, "retried)")
				return
			}

			break
		}

		fmt.Println(message.Text, "->", resp.OutputText())
	}
}
