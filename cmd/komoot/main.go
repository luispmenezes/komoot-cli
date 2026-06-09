package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"komoot-cli/internal/version"
)

const (
	apiBase     = "https://api.komoot.de"
	authBase    = "https://auth-api.main.komoot.net"
	routingBase = "https://routing-api.routing.komoot.net/v2"
	searchBase  = "https://search-api.main.komoot.net"
	feedBase    = "https://feed-api.komoot.de"
	messageBase = "https://message-api.komoot.de"
	mapsBase    = "https://maps-api.komoot.de"
	weatherBase = "https://weather-along-tour-api.komoot.de"
	nameBase    = "https://tour-name-generator.komoot.de"
	clientID    = "komoot-android-9786pt"
	userAgent   = "komoot-cli/0.1 de.komoot.android/2026.22.7"
	tourFields  = "timeline,coordinates,directions,surfaces,way_types,cover_images,descriptions"
	contentJSON = "application/json"
	contentHAL  = "application/hal+json"
)

type config struct {
	AccessToken  string         `json:"access_token,omitempty"`
	RefreshToken string         `json:"refresh_token,omitempty"`
	UserID       string         `json:"user_id,omitempty"`
	APIToken     string         `json:"api_token,omitempty"`
	DisplayName  string         `json:"display_name,omitempty"`
	AuthType     string         `json:"auth_type,omitempty"`
	ClientID     string         `json:"client_id,omitempty"`
	ClientSecret string         `json:"client_secret,omitempty"`
	SavedAt      int64          `json:"saved_at,omitempty"`
	Extra        map[string]any `json:"-"`
}

type cliError string

func (e cliError) Error() string { return string(e) }

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "komoot: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		usage()
		return cliError("missing command")
	}

	switch args[0] {
	case "version":
		return cmdVersion(args[1:])
	case "login":
		return cmdLogin(args[1:])
	case "refresh":
		return cmdRefresh(args[1:])
	case "account":
		return cmdAccount(args[1:])
	case "user":
		return cmdUser(args[1:])
	case "tours":
		return cmdTours(args[1:])
	case "tour":
		return cmdTour(args[1:])
	case "route":
		return cmdRoute(args[1:])
	case "export-gpx":
		return cmdExportGPX(args[1:])
	case "request":
		return cmdRequest(args[1:])
	case "help", "-h", "--help":
		usage()
		return nil
	default:
		usage()
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func usage() {
	fmt.Print(`komoot is a small CLI for selected Komoot API endpoints.

Usage:
  komoot login [flags] USERNAME_OR_EMAIL
  komoot refresh [flags]
  komoot account [flags]
  komoot user [flags] USERNAME
  komoot tours [flags]
  komoot tour [flags] TOUR_ID
  komoot route plan [flags] --point LAT,LON --point LAT,LON
  komoot route create [flags] --point LAT,LON --point LAT,LON
  komoot export-gpx [flags] TOUR_ID
  komoot request [flags] PATH
  komoot version

Common environment:
  KOMOOT_CONFIG         config path
  KOMOOT_ACCESS_TOKEN   access token override
  KOMOOT_PASSWORD       password for login
  KOMOOT_CLIENT_SECRET  OAuth client secret, if required

`)
}

func cmdVersion(args []string) error {
	if len(args) != 0 {
		return cliError("usage: komoot version")
	}
	fmt.Printf("komoot %s (%s, %s)\n", version.Version, version.Commit, version.Date)
	return nil
}

func cmdLogin(args []string) error {
	fs := flag.NewFlagSet("login", flag.ExitOnError)
	configPath := fs.String("config", "", "config file path")
	base := fs.String("auth-base", authBase, "OAuth API base URL")
	cid := fs.String("client-id", clientID, "OAuth client id")
	secret := fs.String("client-secret", os.Getenv("KOMOOT_CLIENT_SECRET"), "OAuth client secret")
	password := fs.String("password", os.Getenv("KOMOOT_PASSWORD"), "Komoot password")
	oauth := fs.Bool("oauth", false, "use OAuth password grant instead of legacy Komoot API token login")
	showTokens := fs.Bool("show-tokens", false, "print full tokens")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return cliError("usage: komoot login [flags] USERNAME_OR_EMAIL")
	}

	cfg, path, err := loadConfig(*configPath)
	if err != nil {
		return err
	}
	if *password == "" {
		p, err := readPassword("Komoot password: ")
		if err != nil {
			return err
		}
		*password = p
	}

	if !*oauth {
		login, err := legacyLogin(fs.Arg(0), *password)
		if err != nil {
			return err
		}
		cfg.UserID = stringValue(login["username"])
		cfg.APIToken = stringValue(login["password"])
		cfg.DisplayName = findString(login, "displayname", "display_name", "name")
		cfg.AuthType = "basic"
		cfg.SavedAt = time.Now().Unix()
		if err := saveConfig(path, cfg); err != nil {
			return err
		}
		if !*showTokens {
			login = redact(login)
		}
		return printJSON(login)
	}

	tokens, err := oauthToken(*base, *cid, *secret, map[string]string{
		"grant_type": "password",
		"username":   fs.Arg(0),
		"password":   *password,
	})
	if err != nil {
		return err
	}
	cfg.ClientID = *cid
	cfg.ClientSecret = *secret
	mergeTokens(&cfg, tokens)
	if err := saveConfig(path, cfg); err != nil {
		return err
	}
	if !*showTokens {
		tokens = redact(tokens)
	}
	return printJSON(tokens)
}

func cmdRefresh(args []string) error {
	fs := flag.NewFlagSet("refresh", flag.ExitOnError)
	configPath := fs.String("config", "", "config file path")
	base := fs.String("auth-base", authBase, "OAuth API base URL")
	cid := fs.String("client-id", "", "OAuth client id")
	secret := fs.String("client-secret", "", "OAuth client secret")
	refreshToken := fs.String("refresh-token", "", "refresh token")
	showTokens := fs.Bool("show-tokens", false, "print full tokens")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, path, err := loadConfig(*configPath)
	if err != nil {
		return err
	}
	if *cid == "" {
		*cid = firstNonEmpty(cfg.ClientID, clientID)
	}
	if *secret == "" {
		*secret = firstNonEmpty(os.Getenv("KOMOOT_CLIENT_SECRET"), cfg.ClientSecret)
	}
	if *refreshToken == "" {
		*refreshToken = cfg.RefreshToken
	}
	if *refreshToken == "" {
		return cliError("no refresh token available; run `komoot login` or pass --refresh-token")
	}

	tokens, err := oauthToken(*base, *cid, *secret, map[string]string{
		"grant_type":    "refresh_token",
		"refresh_token": *refreshToken,
	})
	if err != nil {
		return err
	}
	mergeTokens(&cfg, tokens)
	if err := saveConfig(path, cfg); err != nil {
		return err
	}
	if !*showTokens {
		tokens = redact(tokens)
	}
	return printJSON(tokens)
}

func cmdAccount(args []string) error {
	opts, rest, err := parseAuthFlags("account", args)
	if err != nil {
		return err
	}
	if len(rest) != 0 {
		return cliError("usage: komoot account [flags]")
	}
	cfg, _, err := loadConfig(opts.ConfigPath)
	if err != nil {
		return err
	}
	if cfg.UserID == "" {
		return cliError("no saved Komoot user id available; run `komoot login`")
	}
	return authedGetAndPrint(opts, "/v007/users/"+url.PathEscape(cfg.UserID), nil)
}

func cmdUser(args []string) error {
	opts, rest, err := parseAuthFlags("user", args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return cliError("usage: komoot user [flags] USERNAME")
	}
	return authedGetAndPrint(opts, "/v007/users/"+url.PathEscape(rest[0]), nil)
}

func cmdTours(args []string) error {
	fs := flag.NewFlagSet("tours", flag.ExitOnError)
	opts := addAuthFlags(fs)
	username := fs.String("username", "", "list tours for a specific user")
	page := fs.Int("page", -1, "page")
	limit := fs.Int("limit", -1, "limit")
	tourType := fs.String("type", "", "tour type")
	sport := fs.String("sport", "", "sport filter")
	if err := fs.Parse(args); err != nil {
		return err
	}
	params := url.Values{}
	addIntParam(params, "page", *page)
	addIntParam(params, "limit", *limit)
	addParam(params, "type", *tourType)
	addParam(params, "sport", *sport)
	path := "/v007/tours/"
	if *username != "" {
		path = "/v007/users/" + url.PathEscape(*username) + "/tours/"
	}
	return authedGetAndPrint(opts, path, params)
}

func cmdTour(args []string) error {
	fs := flag.NewFlagSet("tour", flag.ExitOnError)
	opts := addAuthFlags(fs)
	fields := fs.String("fields", tourFields, "fields query parameter")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return cliError("usage: komoot tour [flags] TOUR_ID")
	}
	params := url.Values{}
	addParam(params, "fields", *fields)
	return authedGetAndPrint(opts, "/v007/tours/"+url.PathEscape(fs.Arg(0)), params)
}

func cmdRequest(args []string) error {
	fs := flag.NewFlagSet("request", flag.ExitOnError)
	opts := addAuthFlags(fs)
	query := fs.String("query", "", "raw query string")
	service := fs.String("service", "main", "service host: main, routing, search, feed, message, maps, weather, names")
	method := fs.String("method", http.MethodGet, "HTTP method")
	data := fs.String("data", "", "JSON request body")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return cliError("usage: komoot request [flags] PATH")
	}
	if opts.APIBase == "" || opts.APIBase == apiBase {
		base, err := serviceBase(*service)
		if err != nil {
			return err
		}
		opts.APIBase = base
	}
	params, err := url.ParseQuery(*query)
	if err != nil {
		return err
	}
	var payload any
	if strings.TrimSpace(*data) != "" {
		if err := json.Unmarshal([]byte(*data), &payload); err != nil {
			return fmt.Errorf("invalid --data JSON: %w", err)
		}
	}
	body, err := authedJSON(opts, strings.ToUpper(*method), fs.Arg(0), params, payload)
	if err != nil {
		return err
	}
	return printBody(body)
}

func cmdExportGPX(args []string) error {
	fs := flag.NewFlagSet("export-gpx", flag.ExitOnError)
	opts := addAuthFlags(fs)
	fields := fs.String("fields", tourFields, "fields query parameter")
	output := fs.String("o", "", "output GPX path")
	fs.StringVar(output, "output", "", "output GPX path")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return cliError("usage: komoot export-gpx [flags] TOUR_ID")
	}

	params := url.Values{"fields": []string{*fields}}
	body, err := authedGet(opts, "/v007/tours/"+url.PathEscape(fs.Arg(0)), params)
	if err != nil {
		return err
	}
	var payload any
	if err := json.Unmarshal(body, &payload); err != nil {
		return err
	}
	coords := extractCoordinates(payload)
	if len(coords) < 2 {
		// Planned tours (e.g. `route plan --save`) don't embed the coordinate
		// stream in the detail response; it lives in a dedicated sub-resource.
		coords = fetchTourCoordinates(opts, fs.Arg(0))
	}
	if len(coords) < 2 {
		return cliError("tour response did not contain at least two coordinates")
	}
	name := findString(payload, "name", "tourName", "title")
	if name == "" {
		name = "komoot-tour-" + fs.Arg(0)
	}
	gpx := buildGPX(name, coords)
	if *output == "" {
		fmt.Print(gpx)
		return nil
	}
	return os.WriteFile(*output, []byte(gpx), 0o644)
}

func cmdRoute(args []string) error {
	if len(args) == 0 {
		return cliError("usage: komoot route plan|create [flags]")
	}
	switch args[0] {
	case "plan":
		return cmdRoutePlan(args[1:])
	case "create":
		return cmdRouteCreate(args[1:])
	default:
		return fmt.Errorf("unknown route command %q", args[0])
	}
}

func cmdRoutePlan(args []string) error {
	fs := flag.NewFlagSet("route plan", flag.ExitOnError)
	opts := addAuthFlags(fs)
	var points stringList
	var customTags stringList
	fs.Var(&points, "point", "waypoint as lat,lon or lat,lon,ele; repeat for each waypoint")
	fs.Var(&customTags, "custom-tag", "routing custom tag; repeatable")
	routingAPI := fs.String("routing-base", routingBase, "routing API base URL")
	name := fs.String("name", "", "route name used when --save is set")
	sport := fs.String("sport", "hike", "Komoot sport id, for example hike, touringbicycle, mtb, racebike, jogging")
	constitution := fs.Int("constitution", 3, "Komoot fitness/constitution integer")
	status := fs.String("status", "private", "saved tour status used with --save")
	source := fs.String("source", "", "override saved tour source used with --save")
	origin := fs.String("origin", "", "save_options origin used with --save")
	save := fs.Bool("save", false, "save the planned route to /tours/")
	summary := fs.Bool("summary", false, "print a one-line route summary (distance, climbing, duration) instead of the full coordinate stream")
	dryRun := fs.Bool("dry-run", false, "print the routing request payload instead of sending it")
	printSavePayload := fs.Bool("print-save-payload", false, "print the generated /tours/ payload instead of saving")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return cliError("usage: komoot route plan [flags] --point LAT,LON --point LAT,LON")
	}
	parsed, err := parsePoints(points)
	if err != nil {
		return err
	}
	payload := routingPlanPayload(parsed, *sport, *constitution, customTags)
	if *dryRun {
		return printJSON(payload)
	}
	params := url.Values{
		"_embedded": []string{"coordinates,way_types,directions,surfaces"},
		"sport":     []string{*sport},
	}
	routeOpts := opts
	routeOpts.APIBase = *routingAPI
	body, err := authedJSON(routeOpts, http.MethodPost, "/tour", params, payload)
	if err != nil {
		return err
	}
	if !*save && !*printSavePayload {
		if *summary {
			return printRouteSummary(body)
		}
		return printBody(body)
	}
	var route map[string]any
	if err := json.Unmarshal(body, &route); err != nil {
		return err
	}
	savePayload, err := plannedTourPayloadFromRouting(route, parsed, firstNonEmpty(*name, defaultRouteNameFromPoints(parsed)), *sport, *constitution, *status, *source, *origin)
	if err != nil {
		return err
	}
	if *printSavePayload {
		return printJSON(savePayload)
	}
	body, err = authedJSON(opts, http.MethodPost, "/v007/tours/", nil, savePayload)
	if err != nil {
		return err
	}
	return printBody(body)
}

// printRouteSummary prints the headline metrics of a routed plan (distance,
// elevation gain/loss, peak altitude, Komoot's duration estimate) instead of
// the full coordinate stream, which is the usual question when planning.
func printRouteSummary(body []byte) error {
	var route map[string]any
	if err := json.Unmarshal(body, &route); err != nil {
		return err
	}
	distM, _ := numberAny(route["distance"])
	upM, _ := numberAny(route["elevation_up"])
	downM, _ := numberAny(route["elevation_down"])
	durS, _ := numberAny(route["duration"])
	var maxAlt float64
	var haveAlt bool
	if co := embeddedObject(route, "coordinates"); co != nil {
		for _, item := range arrayValue(co["items"]) {
			if p, ok := parseCoordinate(item); ok && p.Ele != nil && (!haveAlt || *p.Ele > maxAlt) {
				maxAlt = *p.Ele
				haveAlt = true
			}
		}
	}
	fmt.Printf("distance   : %.1f km\n", distM/1000)
	fmt.Printf("climbing   : %.0f m\n", upM)
	fmt.Printf("descent    : %.0f m\n", downM)
	if haveAlt {
		fmt.Printf("max alt    : %.0f m\n", maxAlt)
	}
	if durS > 0 {
		fmt.Printf("duration   : %.1f h (komoot estimate)\n", durS/3600)
	}
	return nil
}

func cmdRouteCreate(args []string) error {
	fs := flag.NewFlagSet("route create", flag.ExitOnError)
	opts := addAuthFlags(fs)
	var points stringList
	var fields stringList
	fs.Var(&points, "point", "waypoint as lat,lon or lat,lon,ele; repeat for each waypoint")
	fs.Var(&fields, "field", "extra top-level JSON field as key=value; repeatable")
	name := fs.String("name", "", "route name")
	sport := fs.String("sport", "hike", "Komoot sport id, for example hike, touringbicycle, mtb, racebike, jogging")
	constitution := fs.String("constitution", "one_way", "route constitution, for example one_way or round_trip")
	routeType := fs.String("type", "tour_planned", "Komoot tour type")
	endpoint := fs.String("endpoint", "/v007/tours/", "API endpoint to create the route")
	method := fs.String("method", http.MethodPost, "HTTP method")
	payloadPath := fs.String("payload", "", "JSON payload file; overrides generated payload")
	dryRun := fs.Bool("dry-run", false, "print payload instead of sending it")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return cliError("usage: komoot route create [flags] --point LAT,LON --point LAT,LON")
	}

	payload, err := routeCreatePayload(*payloadPath, points, *name, *sport, *constitution, *routeType, fields)
	if err != nil {
		return err
	}
	if *dryRun {
		return printJSON(payload)
	}
	body, err := authedJSON(opts, strings.ToUpper(*method), *endpoint, nil, payload)
	if err != nil {
		return err
	}
	var response any
	if err := json.Unmarshal(body, &response); err == nil {
		return printJSON(response)
	}
	_, err = os.Stdout.Write(body)
	return err
}

func parsePoints(rawPoints []string) ([]point, error) {
	if len(rawPoints) < 2 {
		return nil, cliError("route planning requires at least two --point values")
	}
	points := make([]point, 0, len(rawPoints))
	for _, raw := range rawPoints {
		p, err := parsePoint(raw)
		if err != nil {
			return nil, err
		}
		points = append(points, p)
	}
	return points, nil
}

func routingPlanPayload(points []point, sport string, constitution int, customTags []string) map[string]any {
	path := make([]map[string]any, 0, len(points))
	for _, p := range points {
		path = append(path, map[string]any{"location": pointLocation(p)})
	}
	segments := make([]map[string]any, 0, len(points)-1)
	for i := 1; i < len(points); i++ {
		segments = append(segments, map[string]any{"type": "Routed"})
	}
	payload := map[string]any{
		"sport":        sport,
		"constitution": constitution,
		"path":         path,
		"segments":     segments,
	}
	if len(customTags) > 0 {
		payload["custom_tags"] = []string(customTags)
	}
	return payload
}

func plannedTourPayloadFromRouting(route map[string]any, requested []point, name, sport string, constitution int, status, source, origin string) (map[string]any, error) {
	coords := embeddedObject(route, "coordinates")
	if len(coords) == 0 {
		points := extractCoordinates(route)
		if len(points) == 0 {
			points = requested
		}
		coords = map[string]any{"items": pointLocations(points)}
	}
	path := arrayValue(route["path"])
	if len(path) == 0 {
		path = plannedPathFromPoints(requested)
	}
	segments := arrayValue(route["segments"])
	if len(segments) == 0 {
		segments = []any{map[string]any{"from": 0, "to": max(1, len(pointLocations(requested))-1), "type": "Routed"}}
	}
	payload := map[string]any{
		"type":             "tour_planned",
		"status":           status,
		"date":             time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		"name":             name,
		"sport":            firstNonEmpty(stringValue(route["sport"]), sport),
		"constitution":     intValue(route["constitution"], constitution),
		"elevation_up":     intValue(firstPresent(route, "elevation_up", "altitude_up"), 0),
		"elevation_down":   intValue(firstPresent(route, "elevation_down", "altitude_down"), 0),
		"distance":         intValue(route["distance"], 0),
		"duration":         intValue(route["duration"], 0),
		"query":            route["query"],
		"path":             path,
		"segments":         segments,
		"tour_information": firstNonNil(route["tour_information"], []any{}),
		"summary":          firstNonNil(route["summary"], map[string]any{}),
		"difficulty":       firstNonNil(route["difficulty"], map[string]any{}),
		"_embedded": map[string]any{
			"coordinates": coords,
			"way_types":   firstNonNil(embeddedObject(route, "way_types"), map[string]any{"items": []any{}}),
			"surfaces":    firstNonNil(embeddedObject(route, "surfaces"), map[string]any{"items": []any{}}),
			"directions":  firstNonNil(embeddedObject(route, "directions"), map[string]any{"items": []any{}}),
		},
	}
	if route["routing_version"] != nil {
		payload["routing_version"] = route["routing_version"]
	}
	if source != "" {
		payload["source"] = source
	} else {
		payload["source"] = route["source"]
	}
	if len(origin) > 0 {
		payload["_embedded"].(map[string]any)["save_options"] = map[string]any{"origin": origin}
	}
	return payload, nil
}

func routeCreatePayload(payloadPath string, rawPoints []string, name, sport, constitution, routeType string, rawFields []string) (any, error) {
	if payloadPath != "" {
		body, err := os.ReadFile(payloadPath)
		if err != nil {
			return nil, err
		}
		var payload any
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, err
		}
		return payload, nil
	}
	if len(rawPoints) < 2 {
		return nil, cliError("route creation requires at least two --point values")
	}
	coords := make([]map[string]any, 0, len(rawPoints))
	waypoints := make([]map[string]any, 0, len(rawPoints))
	for i, raw := range rawPoints {
		p, err := parsePoint(raw)
		if err != nil {
			return nil, err
		}
		coord := map[string]any{"lat": p.Lat, "lng": p.Lon}
		if p.Ele != nil {
			coord["alt"] = *p.Ele
		}
		coords = append(coords, coord)
		waypoint := map[string]any{
			"lat":  p.Lat,
			"lng":  p.Lon,
			"type": "waypoint",
		}
		if p.Ele != nil {
			waypoint["alt"] = *p.Ele
		}
		if i == 0 {
			waypoint["type"] = "start"
		} else if i == len(rawPoints)-1 {
			waypoint["type"] = "destination"
		}
		waypoints = append(waypoints, waypoint)
	}

	payload := map[string]any{
		"name":         firstNonEmpty(name, defaultRouteName(coords)),
		"type":         routeType,
		"sport":        sport,
		"constitution": constitution,
		"coordinates":  coords,
		"waypoints":    waypoints,
	}
	for _, raw := range rawFields {
		key, value, ok := strings.Cut(raw, "=")
		if !ok || strings.TrimSpace(key) == "" {
			return nil, fmt.Errorf("invalid --field %q, expected key=value", raw)
		}
		payload[strings.TrimSpace(key)] = parseFieldValue(strings.TrimSpace(value))
	}
	return payload, nil
}

func printBody(body []byte) error {
	var payload any
	if err := json.Unmarshal(body, &payload); err == nil {
		return printJSON(payload)
	}
	_, err := os.Stdout.Write(body)
	return err
}

type authOptions struct {
	ConfigPath  string
	APIBase     string
	AccessToken string
}

func addAuthFlags(fs *flag.FlagSet) authOptions {
	opts := authOptions{}
	fs.StringVar(&opts.ConfigPath, "config", "", "config file path")
	fs.StringVar(&opts.APIBase, "api-base", apiBase, "main API base URL")
	fs.StringVar(&opts.AccessToken, "access-token", "", "access token")
	return opts
}

func parseAuthFlags(name string, args []string) (authOptions, []string, error) {
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	opts := addAuthFlags(fs)
	if err := fs.Parse(args); err != nil {
		return opts, nil, err
	}
	return opts, fs.Args(), nil
}

func authedGetAndPrint(opts authOptions, path string, params url.Values) error {
	body, err := authedGet(opts, path, params)
	if err != nil {
		return err
	}
	var payload any
	if err := json.Unmarshal(body, &payload); err == nil {
		return printJSON(payload)
	}
	_, err = os.Stdout.Write(body)
	return err
}

func authedGet(opts authOptions, path string, params url.Values) ([]byte, error) {
	return authedJSON(opts, http.MethodGet, path, params, nil)
}

func authedJSON(opts authOptions, method, path string, params url.Values, payload any) ([]byte, error) {
	cfg, _, err := loadConfig(opts.ConfigPath)
	if err != nil {
		return nil, err
	}
	token := firstNonEmpty(opts.AccessToken, os.Getenv("KOMOOT_ACCESS_TOKEN"), cfg.AccessToken)
	userID := cfg.UserID
	apiToken := cfg.APIToken
	if token == "" && (userID == "" || apiToken == "") {
		return nil, cliError("no credentials available; run `komoot login` or set KOMOOT_ACCESS_TOKEN")
	}
	var body io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, makeURL(firstNonEmpty(opts.APIBase, apiBase), path, params), body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", contentHAL+", "+contentJSON)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	} else {
		req.Header.Set("Authorization", "Basic "+basicAuth(userID, apiToken))
	}
	req.Header.Set("User-Agent", userAgent)
	if payload != nil {
		req.Header.Set("Content-Type", contentJSON)
	}
	return do(req)
}

func serviceBase(name string) (string, error) {
	switch strings.ToLower(name) {
	case "", "main", "api":
		return apiBase, nil
	case "routing", "route":
		return routingBase, nil
	case "search", "discover":
		return searchBase, nil
	case "feed":
		return feedBase, nil
	case "message", "messages":
		return messageBase, nil
	case "maps":
		return mapsBase, nil
	case "weather":
		return weatherBase, nil
	case "name", "names", "tour-name":
		return nameBase, nil
	default:
		return "", fmt.Errorf("unknown service %q", name)
	}
}

func legacyLogin(email, password string) (map[string]any, error) {
	endpoint := apiBase + "/v006/account/email/" + url.PathEscape(email) + "/"
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", contentHAL+", "+contentJSON)
	req.Header.Set("Authorization", "Basic "+basicAuth(email, password))
	req.Header.Set("User-Agent", userAgent)
	body, err := do(req)
	if err != nil {
		return nil, err
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	if stringValue(payload["username"]) == "" || stringValue(payload["password"]) == "" {
		return nil, fmt.Errorf("legacy login response did not include username/api token: %s", string(body))
	}
	payload["auth_type"] = "basic"
	payload["saved_at"] = time.Now().Unix()
	return payload, nil
}

func oauthToken(base, cid, secret string, form map[string]string) (map[string]any, error) {
	values := url.Values{}
	for k, v := range form {
		values.Set(k, v)
	}
	if values.Get("client_id") == "" {
		values.Set("client_id", cid)
	}
	if secret != "" && values.Get("client_secret") == "" {
		values.Set("client_secret", secret)
	}
	req, err := http.NewRequest(http.MethodPost, makeURL(base, "/oauth/token", nil), strings.NewReader(values.Encode()))
	if err != nil {
		return nil, err
	}
	if secret != "" {
		req.Header.Set("Authorization", "Basic "+basicAuth(cid, secret))
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", contentHAL+", "+contentJSON)
	req.Header.Set("User-Agent", userAgent)
	body, err := do(req)
	if err != nil {
		return nil, err
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	if _, ok := payload["access_token"]; !ok {
		if v, ok := payload["accessToken"]; ok {
			payload["access_token"] = v
		}
	}
	if _, ok := payload["refresh_token"]; !ok {
		if v, ok := payload["refreshToken"]; ok {
			payload["refresh_token"] = v
		}
	}
	if payload["access_token"] == nil && payload["refresh_token"] == nil {
		return nil, fmt.Errorf("OAuth response did not contain tokens: %s", string(body))
	}
	payload["saved_at"] = time.Now().Unix()
	return payload, nil
}

func do(req *http.Request) ([]byte, error) {
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %s for %s: %s", resp.Status, req.URL.String(), strings.TrimSpace(string(body)))
	}
	return body, nil
}

func makeURL(base, path string, params url.Values) string {
	if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		u, _ := url.Parse(path)
		if len(params) > 0 {
			q := u.Query()
			for k, vals := range params {
				for _, v := range vals {
					q.Add(k, v)
				}
			}
			u.RawQuery = q.Encode()
		}
		return u.String()
	}
	u := strings.TrimRight(base, "/") + "/" + strings.TrimLeft(path, "/")
	if len(params) > 0 {
		u += "?" + params.Encode()
	}
	return u
}

func loadConfig(path string) (config, string, error) {
	if path == "" {
		path = defaultConfigPath()
	}
	var cfg config
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, path, nil
	}
	if err != nil {
		return cfg, path, err
	}
	if err := json.Unmarshal(body, &cfg); err != nil {
		return cfg, path, err
	}
	return cfg, path, nil
}

func saveConfig(path string, cfg config) error {
	if path == "" {
		path = defaultConfigPath()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	body, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(body, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func defaultConfigPath() string {
	if v := os.Getenv("KOMOOT_CONFIG"); v != "" {
		return expandHome(v)
	}
	if v := os.Getenv("XDG_CONFIG_HOME"); v != "" {
		return filepath.Join(expandHome(v), "komoot-cli", "config.json")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "komoot-cli", "config.json")
}

func expandHome(path string) string {
	if strings.HasPrefix(path, "~/") {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, path[2:])
	}
	return path
}

func mergeTokens(cfg *config, tokens map[string]any) {
	cfg.AccessToken = stringValue(tokens["access_token"])
	if v := stringValue(tokens["refresh_token"]); v != "" {
		cfg.RefreshToken = v
	}
	cfg.SavedAt = time.Now().Unix()
}

func redact(tokens map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range tokens {
		s, ok := v.(string)
		if ok && sensitiveKey(k) {
			if len(s) > 12 {
				out[k] = s[:6] + "..." + s[len(s)-4:]
			} else {
				out[k] = "<redacted>"
			}
			continue
		}
		out[k] = v
	}
	return out
}

func sensitiveKey(key string) bool {
	lower := strings.ToLower(key)
	return strings.Contains(lower, "token") || lower == "password"
}

func basicAuth(username, password string) string {
	return base64.StdEncoding.EncodeToString([]byte(username + ":" + password))
}

type point struct {
	Lat float64
	Lon float64
	Ele *float64
}

type stringList []string

func (s *stringList) String() string {
	return strings.Join(*s, ",")
}

func (s *stringList) Set(value string) error {
	*s = append(*s, value)
	return nil
}

func parsePoint(raw string) (point, error) {
	parts := strings.Split(raw, ",")
	if len(parts) < 2 || len(parts) > 3 {
		return point{}, fmt.Errorf("invalid point %q, expected lat,lon or lat,lon,ele", raw)
	}
	lat, err := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	if err != nil {
		return point{}, fmt.Errorf("invalid latitude in %q: %w", raw, err)
	}
	lon, err := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if err != nil {
		return point{}, fmt.Errorf("invalid longitude in %q: %w", raw, err)
	}
	if lat < -90 || lat > 90 {
		return point{}, fmt.Errorf("invalid latitude %.8f: must be between -90 and 90", lat)
	}
	if lon < -180 || lon > 180 {
		return point{}, fmt.Errorf("invalid longitude %.8f: must be between -180 and 180", lon)
	}
	p := point{Lat: lat, Lon: lon}
	if len(parts) == 3 && strings.TrimSpace(parts[2]) != "" {
		ele, err := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64)
		if err != nil {
			return point{}, fmt.Errorf("invalid elevation in %q: %w", raw, err)
		}
		p.Ele = &ele
	}
	return p, nil
}

// fetchTourCoordinates loads a tour's coordinate stream from the dedicated
// /coordinates sub-resource, used when the detail response omits it (planned
// tours). Returns nil on any error so the caller can fall through to its own
// "not enough coordinates" handling.
func fetchTourCoordinates(opts authOptions, tourID string) []point {
	body, err := authedGet(opts, "/v007/tours/"+url.PathEscape(tourID)+"/coordinates", nil)
	if err != nil {
		return nil
	}
	var payload any
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil
	}
	if m, ok := payload.(map[string]any); ok {
		if pts := parseCoordinateList(m["items"]); len(pts) >= 2 {
			return pts
		}
	}
	return extractCoordinates(payload)
}

func extractCoordinates(v any) []point {
	var candidates []any
	var walk func(any)
	walk = func(cur any) {
		switch x := cur.(type) {
		case map[string]any:
			if c, ok := x["coordinates"]; ok {
				candidates = append(candidates, c)
			}
			for _, val := range x {
				walk(val)
			}
		case []any:
			for _, val := range x {
				walk(val)
			}
		}
	}
	walk(v)

	var best []point
	for _, candidate := range candidates {
		parsed := parseCoordinateList(candidate)
		if len(parsed) > len(best) {
			best = parsed
		}
	}
	return best
}

func parseCoordinateList(v any) []point {
	items, ok := v.([]any)
	if !ok {
		return nil
	}
	points := make([]point, 0, len(items))
	for _, item := range items {
		if p, ok := parseCoordinate(item); ok {
			points = append(points, p)
		}
	}
	return points
}

func parseCoordinate(v any) (point, bool) {
	switch x := v.(type) {
	case map[string]any:
		lat, latOK := numberAny(firstPresent(x, "lat", "latitude"))
		lon, lonOK := numberAny(firstPresent(x, "lng", "lon", "longitude"))
		if !latOK || !lonOK {
			return point{}, false
		}
		p := point{Lat: lat, Lon: lon}
		if ele, ok := numberAny(firstPresent(x, "alt", "altitude", "ele", "elevation")); ok {
			p.Ele = &ele
		}
		return p, true
	case []any:
		if len(x) < 2 {
			return point{}, false
		}
		first, ok1 := numberAny(x[0])
		second, ok2 := numberAny(x[1])
		if !ok1 || !ok2 {
			return point{}, false
		}
		var ele *float64
		if len(x) > 2 {
			if e, ok := numberAny(x[2]); ok {
				ele = &e
			}
		}
		if first >= -90 && first <= 90 && second >= -180 && second <= 180 {
			return point{Lat: first, Lon: second, Ele: ele}, true
		}
		return point{Lat: second, Lon: first, Ele: ele}, true
	default:
		return point{}, false
	}
}

func pointLocation(p point) map[string]any {
	location := map[string]any{"lat": p.Lat, "lng": p.Lon}
	if p.Ele != nil {
		location["alt"] = *p.Ele
	}
	return location
}

func pointLocations(points []point) []any {
	out := make([]any, 0, len(points))
	for _, p := range points {
		out = append(out, pointLocation(p))
	}
	return out
}

func plannedPathFromPoints(points []point) []any {
	out := make([]any, 0, len(points))
	for i, p := range points {
		out = append(out, map[string]any{
			"location": pointLocation(p),
			"index":    i,
		})
	}
	return out
}

func embeddedObject(m map[string]any, key string) map[string]any {
	if obj, ok := m[key].(map[string]any); ok {
		return obj
	}
	if embedded, ok := m["_embedded"].(map[string]any); ok {
		if obj, ok := embedded[key].(map[string]any); ok {
			return obj
		}
	}
	return nil
}

func arrayValue(v any) []any {
	switch x := v.(type) {
	case []any:
		return x
	default:
		return nil
	}
}

func buildGPX(name string, points []point) string {
	var buf bytes.Buffer
	buf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	buf.WriteString(`<gpx version="1.1" creator="komoot-cli" xmlns="http://www.topografix.com/GPX/1/1">` + "\n")
	buf.WriteString("  <trk><name>")
	xml.EscapeText(&buf, []byte(name))
	buf.WriteString("</name><trkseg>\n")
	for _, p := range points {
		if p.Ele == nil {
			fmt.Fprintf(&buf, `    <trkpt lat="%.8f" lon="%.8f" />`+"\n", p.Lat, p.Lon)
		} else {
			fmt.Fprintf(&buf, `    <trkpt lat="%.8f" lon="%.8f"><ele>%.2f</ele></trkpt>`+"\n", p.Lat, p.Lon, *p.Ele)
		}
	}
	buf.WriteString("  </trkseg></trk>\n</gpx>\n")
	return buf.String()
}

func defaultRouteName(coords []map[string]any) string {
	if len(coords) < 2 {
		return "Komoot route"
	}
	start := coords[0]
	end := coords[len(coords)-1]
	return fmt.Sprintf("Route %.5f,%.5f to %.5f,%.5f", start["lat"], start["lng"], end["lat"], end["lng"])
}

func defaultRouteNameFromPoints(points []point) string {
	if len(points) < 2 {
		return "Komoot route"
	}
	start := points[0]
	end := points[len(points)-1]
	return fmt.Sprintf("Route %.5f,%.5f to %.5f,%.5f", start.Lat, start.Lon, end.Lat, end.Lon)
}

func parseFieldValue(value string) any {
	if value == "true" {
		return true
	}
	if value == "false" {
		return false
	}
	if value == "null" {
		return nil
	}
	if i, err := strconv.ParseInt(value, 10, 64); err == nil {
		return i
	}
	if f, err := strconv.ParseFloat(value, 64); err == nil {
		return f
	}
	var decoded any
	if err := json.Unmarshal([]byte(value), &decoded); err == nil {
		return decoded
	}
	return value
}

func findString(v any, keys ...string) string {
	switch x := v.(type) {
	case map[string]any:
		for _, key := range keys {
			if s := stringValue(x[key]); s != "" {
				return s
			}
		}
		for _, val := range x {
			if s := findString(val, keys...); s != "" {
				return s
			}
		}
	case []any:
		for _, val := range x {
			if s := findString(val, keys...); s != "" {
				return s
			}
		}
	}
	return ""
}

func printJSON(v any) error {
	body, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(body))
	return nil
}

func addParam(values url.Values, key, value string) {
	if value != "" {
		values.Set(key, value)
	}
}

func addIntParam(values url.Values, key string, value int) {
	if value >= 0 {
		values.Set(key, strconv.Itoa(value))
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func firstNonNil(values ...any) any {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}

func firstPresent(m map[string]any, keys ...string) any {
	for _, key := range keys {
		if v, ok := m[key]; ok {
			return v
		}
	}
	return nil
}

func intValue(v any, fallback int) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	case float32:
		return int(x)
	case json.Number:
		i, err := x.Int64()
		if err == nil {
			return int(i)
		}
		f, err := x.Float64()
		if err == nil {
			return int(f)
		}
	case string:
		i, err := strconv.Atoi(x)
		if err == nil {
			return i
		}
	}
	return fallback
}

func stringValue(v any) string {
	switch x := v.(type) {
	case string:
		return x
	default:
		return ""
	}
}

func numberAny(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
