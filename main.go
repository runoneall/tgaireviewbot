package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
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

//go:embed i18n.json
var i18njson []byte

type i18nitem struct {
	BotTokenRequired      string `json:"bot_token_required"`
	OpenAIBaseURLRequired string `json:"openai_baseurl_required"`
	OpenAIAPIKeyRequired  string `json:"openai_apikey_required"`
	AIModelRequired       string `json:"ai_model_required"`
	UpstreamError         string `json:"upstream_error"`
	UserViolation         string `json:"user_violation"`
	UserWillBan           string `json:"user_will_ban"`
	UserBanned            string `json:"user_banned"`
}

var (
	bot_token          string
	ignore_char_length int
	dev_mode           bool
	max_thread         int
	openai_baseurl     string
	openai_apikey      string
	ai_model           string
	max_retry          int
	max_violation      int
)

var (
	verifypool chan func()
	commitpool chan func()
	aiclient   openai.Client
	prompttpl  *template.Template
	recordfile *os.File
	records    = map[int64]uint8{}
	i18n       = i18nitem{}
)

func main() {
	defer func() {
		if err := recover(); err != nil {
			log.Fatal(err)
		}
	}()

	readenv()
	defer recordfile.Close()
	go verifier()
	go commiter()
	startbot()
}

func readenv() {
	var err error

	var i18ndata map[string]i18nitem
	if err = json.Unmarshal(i18njson, &i18ndata); err != nil {
		panic(err)
	}

	var exist bool
	env_language := os.Getenv("language")
	i18n, exist = i18ndata[env_language]
	if !exist {
		panic("language not supported")
	}

	env_bot_token := os.Getenv("bot_token")
	if env_bot_token == "" {
		panic(i18n.BotTokenRequired)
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
		panic(i18n.OpenAIBaseURLRequired)
	}

	openai_baseurl = env_openai_baseurl

	env_openai_apikey := os.Getenv("openai_apikey")
	if env_openai_apikey == "" {
		panic(i18n.OpenAIAPIKeyRequired)
	}

	openai_apikey = env_openai_apikey

	env_ai_model := os.Getenv("ai_model")
	if env_ai_model == "" {
		panic(i18n.AIModelRequired)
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

	recordfile, err = os.OpenFile("records", os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		panic(err)
	}

	for {
		buf := make([]byte, 9)
		if _, err := io.ReadFull(recordfile, buf); err != nil {
			break
		}

		key := int64(binary.LittleEndian.Uint64(buf[:8]))
		value := buf[8]
		records[key] = value
	}

	env_max_violation := os.Getenv("max_violation")
	max_violation, err = strconv.Atoi(env_max_violation)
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

	sender := message.From
	if sender == nil {
		return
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

				log.Printf(i18n.UpstreamError+"\n", err, max_retry)
				return
			}

			break
		}

		if resp.OutputText() == "NO" {
			return
		}

		commitpool <- func() {
			b.DeleteMessage(ctx, &bot.DeleteMessageParams{
				ChatID:    chat.ID,
				MessageID: message.ID,
			})

			cur_violation, exist := getrecord(sender.ID)
			if !exist {
				setrecord(sender.ID, 0)
				cur_violation = 0
			}

			if cur_violation < math.MaxUint8 {
				cur_violation++
			}

			setrecord(sender.ID, cur_violation)

			if cur_violation < uint8(max_violation) {
				b.SendMessage(ctx, &bot.SendMessageParams{
					ChatID: chat.ID,
					Text:   fmt.Sprintf(i18n.UserViolation, sender.Username, cur_violation, max_violation),
				})

			} else if cur_violation == uint8(max_violation) {
				b.SendMessage(ctx, &bot.SendMessageParams{
					ChatID: chat.ID,
					Text:   fmt.Sprintf(i18n.UserWillBan, sender.Username),
				})

			} else {
				if !dev_mode {
					b.BanChatMember(ctx, &bot.BanChatMemberParams{
						ChatID: chat.ID,
						UserID: sender.ID,
					})
				}

				b.SendMessage(ctx, &bot.SendMessageParams{
					ChatID: chat.ID,
					Text:   fmt.Sprintf(i18n.UserBanned, sender.Username),
				})
			}
		}
	}
}

func getrecord(key int64) (uint8, bool) {
	value, exist := records[key]
	return value, exist
}

func setrecord(key int64, value uint8) error {
	records[key] = value

	recordfile.Seek(0, io.SeekStart)
	recordfile.Truncate(0)

	for k, v := range records {
		buf := make([]byte, 9)

		binary.LittleEndian.PutUint64(buf[:8], uint64(k))
		buf[8] = v
		if _, err := recordfile.Write(buf); err != nil {
			return err
		}
	}

	return nil
}
