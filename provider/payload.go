package provider

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

var (
	numericIDPattern = regexp.MustCompile(`^[1-9][0-9]*$`)
	imdbIDPattern    = regexp.MustCompile(`^tt[0-9]+$`)

	errMissingTVDB      = errors.New("Cet épisode n'a pas d'identifiant TVDB, requis par BetaSeries / This episode has no TVDB ID, which BetaSeries needs")
	errMissingIMDb      = errors.New("Ce film n'a pas d'identifiant IMDb, requis par BetaSeries / This movie has no IMDb ID, which BetaSeries needs")
	errUnsupportedMedia = errors.New("BetaSeries accepte seulement les films et les épisodes / BetaSeries accepts only movies and episodes")
)

// defaultUsername is sent when no Plex username is set.
const defaultUsername = "Silo"

// plexPayload is the part of a Plex "media.scrobble" webhook that BetaSeries
// reads. The server, player, and rating keys are placeholders.
type plexPayload struct {
	Event    string       `json:"event"`
	User     bool         `json:"user"`
	Owner    bool         `json:"owner"`
	Account  plexAccount  `json:"Account"`
	Server   plexServer   `json:"Server"`
	Player   plexPlayer   `json:"Player"`
	Metadata plexMetadata `json:"Metadata"`
}

type plexAccount struct {
	ID    int    `json:"id"`
	Thumb string `json:"thumb"`
	Title string `json:"title"`
}

type plexServer struct {
	Title string `json:"title"`
	UUID  string `json:"uuid"`
}

type plexPlayer struct {
	Local         bool   `json:"local"`
	PublicAddress string `json:"publicAddress"`
	Title         string `json:"title"`
	UUID          string `json:"uuid"`
}

type plexMetadata struct {
	LibrarySectionType   string `json:"librarySectionType"`
	LibrarySectionID     int    `json:"librarySectionID"`
	RatingKey            string `json:"ratingKey"`
	Key                  string `json:"key"`
	ParentRatingKey      string `json:"parentRatingKey,omitempty"`
	GrandparentRatingKey string `json:"grandparentRatingKey,omitempty"`
	Type                 string `json:"type"`
	Title                string `json:"title"`
	GrandparentTitle     string `json:"grandparentTitle,omitempty"`
	ParentTitle          string `json:"parentTitle,omitempty"`
	// Pointers, so movies omit them but season 0 (specials) is still sent.
	ParentIndex *int32     `json:"parentIndex,omitempty"`
	Index       *int32     `json:"index,omitempty"`
	Year        int32      `json:"year,omitempty"`
	LegacyGUID  string     `json:"guid,omitempty"`
	GUIDs       []plexGUID `json:"Guid"`
}

type plexGUID struct {
	ID string `json:"id"`
}

// buildPayload returns the Plex webhook JSON that marks media as watched for
// the given Plex username, which may be empty. Its errors are safe to show to the user.
func buildPayload(media *pluginv1.WatchSyncMedia, username string) ([]byte, error) {
	metadata, err := buildMetadata(media)
	if err != nil {
		return nil, err
	}
	if username == "" {
		username = defaultUsername
	}
	payload := plexPayload{
		Event:    "media.scrobble",
		User:     true,
		Owner:    true,
		Account:  plexAccount{ID: 1, Title: username},
		Server:   plexServer{Title: "Silo", UUID: "silo"},
		Player:   plexPlayer{Local: true, PublicAddress: "127.0.0.1", Title: "Silo", UUID: "silo"},
		Metadata: metadata,
	}
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(payload); err != nil {
		return nil, fmt.Errorf("encode Plex payload: %w", err)
	}
	return bytes.TrimSpace(body.Bytes()), nil
}

func buildMetadata(media *pluginv1.WatchSyncMedia) (plexMetadata, error) {
	switch media.GetMediaType() {
	case pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_EPISODE:
		return episodeMetadata(media)
	case pluginv1.WatchSyncMediaType_WATCH_SYNC_MEDIA_TYPE_MOVIE:
		return movieMetadata(media)
	default:
		return plexMetadata{}, errUnsupportedMedia
	}
}

func episodeMetadata(media *pluginv1.WatchSyncMedia) (plexMetadata, error) {
	tvdbID := media.GetExternalIds()["tvdb"]
	if !numericIDPattern.MatchString(tvdbID) {
		return plexMetadata{}, errMissingTVDB
	}
	season, episode := media.GetSeasonNumber(), media.GetEpisodeNumber()
	return plexMetadata{
		LibrarySectionType:   "show",
		LibrarySectionID:     1,
		RatingKey:            "1",
		Key:                  "/library/metadata/1",
		ParentRatingKey:      "2",
		GrandparentRatingKey: "3",
		Type:                 "episode",
		Title:                media.GetTitle(),
		GrandparentTitle:     media.GetSeriesTitle(),
		ParentTitle:          fmt.Sprintf("Season %d", season),
		ParentIndex:          &season,
		Index:                &episode,
		GUIDs:                []plexGUID{{ID: "tvdb://" + tvdbID}},
	}, nil
}

func movieMetadata(media *pluginv1.WatchSyncMedia) (plexMetadata, error) {
	imdbID := media.GetExternalIds()["imdb"]
	if !imdbIDPattern.MatchString(imdbID) {
		return plexMetadata{}, errMissingIMDb
	}
	guids := []plexGUID{{ID: "imdb://" + imdbID}}
	if tmdbID := media.GetExternalIds()["tmdb"]; numericIDPattern.MatchString(tmdbID) {
		guids = append(guids, plexGUID{ID: "tmdb://" + tmdbID})
	}
	return plexMetadata{
		LibrarySectionType: "movie",
		LibrarySectionID:   2,
		RatingKey:          "1",
		Key:                "/library/metadata/1",
		Type:               "movie",
		Title:              media.GetTitle(),
		Year:               media.GetYear(),
		LegacyGUID:         "com.plexapp.agents.imdb://" + imdbID + "?lang=en",
		GUIDs:              guids,
	}, nil
}
