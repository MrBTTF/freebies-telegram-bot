package bot

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"log"
	"math/rand"
	"time"

	"github.com/freebies-telegram-bot/internal/db"
	"github.com/freebies-telegram-bot/internal/fetchers"
	"github.com/freebies-telegram-bot/internal/metrics"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

var (
	//go:embed keys/telegram_token.txt
	ApiToken string

	rnd = rand.New(rand.NewSource(time.Now().UnixNano()))
)

type LinksFetcher interface {
	Fetch(context.Context, time.Time) (fetchers.Fetch, error)
}

type BotStorage interface {
	StoreSubscriber(ctx context.Context, chatId int64, sinceTime time.Time) error
	DeleteSubscriber(ctx context.Context, chatId int) error
	GetSubscriber(ctx context.Context, chatId int) (db.Subscriber, error)
}

type Bot struct {
	botApi  *tgbotapi.BotAPI
	storage BotStorage
	links   LinksFetcher
}

func NewBot(storage BotStorage, links LinksFetcher) (*Bot, error) {
	bot, err := tgbotapi.NewBotAPI(ApiToken)
	if err != nil {
		return nil, err
	}

	// bot.Debug = true

	log.Printf("Authorized on account %s", bot.Self.UserName)

	return &Bot{
		botApi:  bot,
		storage: storage,
		links:   links,
	}, nil
}

func (b *Bot) Run(ctx context.Context) {
	u := tgbotapi.NewUpdate(0)
	u.Timeout = 60 * 5

	updates := b.botApi.GetUpdatesChan(u)

	go func() {
		<-ctx.Done() // Blocks until you hit Ctrl+C
		b.botApi.StopReceivingUpdates()
	}()

	for {
		select {
		case <-ctx.Done():
			log.Println("Bot shutdown")
			return

		case update, ok := <-updates:
			if !ok {
				return
			}

			if update.Message == nil { // ignore any non-Message Updates
				continue
			}
			chatID := int64(update.Message.Chat.ID)

			now := time.Now().UTC().Truncate(24 * time.Hour)

			switch update.Message.Command() {
			case "start":
				err := b.storage.StoreSubscriber(ctx, chatID, now)
				if err != nil {
					log.Println(err)
				}

				b.SendMsgWithMarkdown(update.Message.Chat.ID, "Hey\\! I'll be posting new freebies from steam community on pikabu\\.ru\\. Type _*/*_ to see the list of commands\\. 🙂")
				b.SendPostsToUser(ctx, update.Message.Chat.ID, 0)

			case "today":
				b.SendPostsToUser(ctx, update.Message.Chat.ID, 1)
			case "yesterday":
				b.SendPostsToUser(ctx, update.Message.Chat.ID, 2)
			case "week":
				b.SendPostsToUser(ctx, update.Message.Chat.ID, 8)
			case "month":
				b.SendPostsToUser(ctx, update.Message.Chat.ID, 31)
			case "receive":
				_, err := b.storage.GetSubscriber(ctx, int(chatID))
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					log.Println(err)
				} else if !errors.Is(err, sql.ErrNoRows) {
					err = b.storage.DeleteSubscriber(ctx, int(chatID))
					if err != nil {
						log.Println(err)
					}
					err = b.SendMsg(update.Message.Chat.ID, "I won't be posting new freebies anymore. 😐")
					if err != nil {
						log.Println(err)
					}
				} else {
					err = b.storage.StoreSubscriber(ctx, chatID, now)
					if err != nil {
						log.Println(err)
					}
					err = b.SendMsg(update.Message.Chat.ID, "I'll be posting new freebies from now on as soon as I find some. 😉")
					if err != nil {
						log.Println(err)
					}
				}
			case "":
			default:
				err := b.SendMsgWithMarkdown(update.Message.Chat.ID, "Unknown command 🧐\\. Type _*/*_")
				if err != nil {
					log.Println(err)
				}
			}
		}
	}
}

func (b *Bot) SendMsg(chatId int64, message string) error {
	msg := tgbotapi.NewMessage(chatId, message)
	_, err := b.botApi.Send(msg)
	return err
}

func (b *Bot) SendMsgWithMarkdown(chatId int64, message string) error {
	msg := tgbotapi.NewMessage(chatId, message)
	msg.ParseMode = "MarkdownV2"
	msg.DisableWebPagePreview = true
	_, err := b.botApi.Send(msg)
	return err
}

func (b *Bot) SendPostsToUser(ctx context.Context, chatID int64, sinceDays int) {
	sinceTime := time.Now().UTC().AddDate(0, 0, -sinceDays)
	fetch, err := b.fetchLinks(ctx, sinceTime)
	if err != nil {
		log.Println(err)
	}
	if len(fetch.Links) == 0 {
		if sinceDays == 0 {
			b.SendMsg(chatID, "No freebies for today 😕")
		} else {
			b.SendMsg(chatID, "No freebies so far 😕")
		}
	} else {
		b.SendMsg(chatID, "Here are some freebies for you 😉")
		b.sendLinks(chatID, fetch.Links)
	}
}

func (b *Bot) sendLinks(chatId int64, links []fetchers.Link) {
	for _, link := range links {
		b.SendMsg(chatId, link.Link+"\n"+link.Title+"\n"+link.Description)
	}
	log.Printf("%d posts send to subscriber: %d", len(links), chatId)
	metrics.FreebieDeliveries.Add(float64(len(links)))
}

func (b *Bot) fetchLinks(ctx context.Context, sinceTime time.Time) (fetchers.Fetch, error) {
	fetch, err := b.links.Fetch(ctx, sinceTime)
	if err != nil {
		return fetchers.Fetch{}, err
	}
	metrics.LinksRequests.Add(1)
	if len(fetch.Links) != 0 {
		log.Printf("Fetched %d posts in total for %s", len(fetch.Links), sinceTime.String())
		metrics.FetchedRequests.Add(float64(len(fetch.Links)))
	}
	return fetch, nil
}
