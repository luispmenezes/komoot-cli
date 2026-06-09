# komoot-cli

Small unofficial Go CLI for selected Komoot account, tour, route planning, and
GPX export workflows.

This project is unofficial and is not affiliated with, endorsed by, or supported
by Komoot. Use it with your own account and at your own risk.

## Public Repo Safety

Do not commit Komoot credentials, `~/.config/komoot-cli/config.json`, local
toolchains, generated binaries, archives, logs, or temporary files. The
repository `.gitignore` excludes local tooling, build cache, archives, extracted
files, and common local config files.

## Build

```sh
go build -o komoot ./cmd/komoot
```

The CLI uses only the Go standard library.

## Usage

```sh
./komoot login you@example.com
./komoot refresh
./komoot account
./komoot user USERNAME
./komoot tours --username USERNAME --limit 20
./komoot tour TOUR_ID
./komoot route plan --sport hike \
  --point 38.7223,-9.1393 \
  --point 38.7110,-9.1600
./komoot route plan --save --name "Lisbon walk" --sport hike \
  --point 38.7223,-9.1393 \
  --point 38.7110,-9.1600
./komoot route create --name "Lisbon walk" --sport hike \
  --point 38.7223,-9.1393 \
  --point 38.7110,-9.1600
./komoot export-gpx TOUR_ID -o tour.gpx
./komoot request /sports/
```

Tokens are stored in `~/.config/komoot-cli/config.json` with mode `0600`.
You can also use `KOMOOT_ACCESS_TOKEN`, `KOMOOT_PASSWORD`,
`KOMOOT_CLIENT_SECRET`, or `KOMOOT_CONFIG`.

The default login flow follows existing unofficial Komoot download tools:

1. `GET https://api.komoot.de/v006/account/email/{email}/`
2. Basic auth with `{email}:{password}`
3. Store the returned `username` and Komoot API `password` token
4. Use Basic auth with `{username}:{api_token}` for later API calls

OAuth token login is also available with `komoot login --oauth`.

## Creating Routes

`route plan` asks Komoot for a routed path between waypoints:

1. `POST https://routing-api.routing.komoot.net/v2/tour`
2. Request `_embedded=coordinates,way_types,directions,surfaces`
3. Body with `sport`, integer `constitution`, waypoint `path`, and routed
   `segments`

By default it prints the enriched route returned by routing. Add `--summary`
for a one-line readout (distance, climbing, descent, peak altitude, Komoot's
duration estimate) instead of the full coordinate stream:

```sh
./komoot route plan --summary --sport racebike \
  --point 40.6265,-8.6463 \
  --point 40.8670,-8.2669
```

Add `--save` to create a private planned tour through `POST /v007/tours/`.

```sh
./komoot route plan --save \
  --name "Morning ride" \
  --sport touringbicycle \
  --point 38.7223,-9.1393 \
  --point 38.7110,-9.1600
```

Use `--dry-run` to inspect the routing request JSON, or
`--print-save-payload` to inspect the generated `/v007/tours/` payload without
creating the tour.

```sh
./komoot route plan --print-save-payload \
  --name "Morning ride" \
  --sport touringbicycle \
  --point 38.7223,-9.1393 \
  --point 38.7110,-9.1600
```

`route create` is a lower-level escape hatch for directly POSTing a generated or
provided planned-tour payload to the main API. If Komoot expects a different
exact create shape for your account, provide it directly:

```sh
./komoot route create --payload route.json
```

Useful route flags:

- `--endpoint`: override the create endpoint, default `/v007/tours/`
- `--routing-base`: override the routing host, default `https://routing-api.routing.komoot.net/v2`
- `--method`: override the HTTP method, default `POST`
- `--field key=value`: add top-level JSON fields to the generated payload
- `--api-base`: override the API host

## Generic Requests

`request` can call any mapped service host:

```sh
./komoot request /sports/
./komoot request --service search '/v1/discover?query=lisbon&sport=hike'
./komoot request --service routing --method POST --data '{"sport":"hike","constitution":3,"path":[{"location":{"lat":38.7223,"lng":-9.1393}},{"location":{"lat":38.711,"lng":-9.16}}],"segments":[{"type":"Routed"}]}' '/tour?_embedded=coordinates,way_types,directions,surfaces&sport=hike'
```

Known service names are `main`, `routing`, `search`, `feed`, `message`, `maps`,
`weather`, and `names`.

`export-gpx` fetches tour details, extracts the longest `coordinates` array from
the response, and writes a GPX 1.1 track locally. Planned tours (created with
`route plan --save`) don't embed the coordinate stream in the detail response,
so `export-gpx` falls back to the `/v007/tours/{id}/coordinates` sub-resource
for them automatically.
