# Spot++ — Fase 5: technische architectuur

_Stand: 2 december 2026 · status: **ter goedkeuring**. Na akkoord start fase 6 (bouw)._

## 1. In één oogopslag

| Onderdeel | Keuze | Waarom |
|---|---|---|
| Backend | **Go 1.24+**, alleen de standaardbibliotheek plus enkele kleine pakketten | Snelste praktische keuze: gecompileerd, goedkope goroutines voor tientallen NNTP-verbindingen, één statisch binary. Dezelfde stack en pijplijn als Afterfeed. |
| Frontend | **Svelte 5 + Vite + TypeScript** | Kleine bundel en weinig werk tijdens het draaien; kort gezegd sneller dan React. Wordt in het binary ingebed. |
| Database | **SQLite in WAL-modus** (`mattn/go-sqlite3`, de driver van Afterfeed) | Draait in de container, heeft geen tweede service nodig, kent crash-veilige transacties en is snel bij één schrijver en veel lezers. |
| Zoeken | **SQLite FTS5**: een woordindex plus een trigramindex | Strikt zoeken met gedeeltelijke termen, filteren per veld en sorteren op relevantie, zonder Meilisearch. |
| Achtergrondtaken | **Eigen worker in hetzelfde proces**, met taken en checkpoints in de database | Overleeft een browserrefresh en een containerherstart en hervat precies waar hij was. |
| Live status | **Server-Sent Events** plus een REST-momentopname | Eenvoudiger dan WebSockets, werkt door reverse proxies en is genoeg voor eenrichtingsupdates. |
| Container | **Eén image** (amd64/arm64), volume `/data`, een Docker-secret voor de sleutel, poort **8384** | Staat al in de repository en de pijplijn draait. |

**Afgewezen:**
- **PostgreSQL:** vraagt een tweede container en levert bij deze omvang geen winst op. Optioneel via een adapter kan later, maar is niet nodig.
- **Meilisearch:** extra service, extra geheugen, en de zoekresultaten moeten strikt zijn, terwijl Meilisearch juist typo-tolerant is.
- **Rust:** hooguit marginaal sneller, omdat het netwerk en de database de echte grens bepalen, en het bouwen duurt merkbaar langer.

## 2. Opbouw van de container

```
┌──────────────────────── container spotpp (poort 8384) ────────────────────────┐
│  HTTP-server                                                                   │
│   ├─ /            Svelte-app (ingebed)                                         │
│   ├─ /api/...     JSON-API voor de app (sessie + CSRF)                         │
│   ├─ /api/events  SSE: retrieve-voortgang, downloads, meldingen                │
│   ├─ /newznab/api en /api?t=...  Newznab (API-sleutel), los van de app        │
│   └─ /healthz                                                                  │
│  Worker-planner ── taken: eerste retrieve, onderhoud, aanvullen, opschonen     │
│  NNTP-pool ───────── max N verbindingen (eerste retrieve / onderhoud)          │
│  Downloadclients ─── SABnzbd, NZBGet                                           │
│  SQLite (WAL) ────── /data/spotpp.db                                           │
└────────────────────────────────────────────────────────────────────────────────┘
/data/spotpp.db       database en zoekindex
/data/cache/images/   verkleinde spotafbeeldingen (begrensd, wordt opgeschoond)
/data/cache/nzb/      opgehaalde NZB's (gecomprimeerd)
/data/backups/        automatische back-ups, ook vóór elke migratie
/run/secrets/spotpp_master_key   encryptiesleutel (Docker-secret, alleen-lezen)
```

Newznab draait in hetzelfde proces, maar zonder sessie of frontend: Arr-apps werken ook als niemand de webinterface open heeft.

## 3. Backend: pakketindeling

| Pakket | Verantwoordelijkheid |
|---|---|
| `internal/config` | Alleen de deploymentinstellingen (`SPOTPP_DATA_DIR`, `SPOTPP_PORT`). Al het andere staat in de database. |
| `internal/db` | Verbindingen (één schrijver, meerdere lezers), migraties met back-up vooraf, onderhoud (`optimize`, `VACUUM` op schema). |
| `internal/secrets` | AES-256-GCM-versleuteling van geheimen met een sleutel-ID, zodat de sleutel te vervangen is. Leest de Docker-secret. |
| `internal/auth` | Gebruikers, rollen en rechten, Argon2id, sessies, CSRF, rate limiting, API-sleutels, setup-token. |
| `internal/nntp` | Eigen NNTP-client: TLS, `AUTHINFO`, `GROUP`, `XOVER`, `HEAD`, `BODY`, `POST` en pipelining, met een pool en back-off. Er is geen bruikbare Go-bibliotheek, dus deze bouwen we zelf, met tests tegen een nep-NNTP-server. |
| `internal/spotnet` | Parsen van header, `X-XML`, categorieën en reacties; RSA-verificatie en spotter-ID; decoderen van NZB en afbeeldingen; hashcash en ondertekening voor het plaatsen van reacties. |
| `internal/retrieve` | Taken voor de eerste retrieve, het onderhoud en het aanvullen, met checkpoints, fasen, voortgang en foutherstel. |
| `internal/search` | Parser voor de zoeksyntax, keuze van zoekvelden, opbouw van de FTS-query, filters, sortering en fragmenten. |
| `internal/newznab` | `caps`, `search`, `tvsearch`, `movie`, `music`, `book`, `details` en `get`; categoriemapping; XML en JSON. |
| `internal/downloads` | Clients voor SABnzbd en NZBGet, uitlezen van voortgang, downloadgeschiedenis, incognito. |
| `internal/images` | Ophalen van Usenet of een URL, decoderen (JPEG/PNG/GIF/BMP), verkleinen tot 88 en 640 px, LRU-cache. |
| `internal/api` | REST-handlers voor de app, met invoervalidatie en foutcodes die de frontend vertaalt. |
| `internal/events` | SSE-hub: per gebruiker, rechtenbewust, met een herhaalbaar laatste-stand-bericht. |

## 4. Database

**Instellingen:** `journal_mode=WAL`, `synchronous=NORMAL`, `foreign_keys=ON` en `busy_timeout`. Eén schrijfverbinding (de worker schrijft in batches van ongeveer 1.000 spots per transactie) en een pool leesverbindingen. Daardoor merken gebruikers niets van een lopende retrieve.

**Tabellen:**

| Groep | Tabellen |
|---|---|
| Configuratie | `settings` (gewone instellingen), `secrets` (versleutelde waarden met sleutel-ID), `setup_state` |
| Gebruikers | `users`, `user_permissions`, `sessions` (alleen de hash van het token), `api_keys` (alleen de hash), `user_prefs`, `audit_log` (beheeracties) |
| Spots | `spots` (header: bericht-ID, titel, poster, spotter-ID, categorie en hoofdtype, grootte, datum, geverifieerd, ingetrokken), `spot_subcats` (geïndexeerd voor filters), `spot_full` (omschrijving, website, verwijzingen naar NZB en afbeelding, oorspronkelijke XML), `spot_ids` (IMDb-, TVDB- en TVMaze-ID, releasenaam, resolutie, seizoen/aflevering) |
| Community | `comments`, `reports`, `moderation`, `poster_blacklist` |
| Per gebruiker | `favorites`, `views`, `downloads`, `saved_searches` (zoektermen, velden, filters, laatst gezien), `seen` |
| Werk | `jobs` (soort, status, fase, voortgang, fout), `job_checkpoints` (groep en laatste artikelnummer), `retrieve_runs` (geschiedenis) |
| Cache | `image_cache`, `nzb_cache` (pad, grootte, laatst gebruikt) |

**Omvang (schatting, te meten in fase 6):** voor een jaar Spotnet reken ik op ruim 1 miljoen spots, waarvoor 2 tot 4 GB aan database en indexen nodig is. Dit moet bevestigd worden met echte data.

## 5. Zoeken (strikt, met instelbare velden)

**Twee FTS5-indexen**, bijgewerkt in dezelfde transactie als de spots:

| Index | Tokenizer | Kolommen | Waarvoor |
|---|---|---|---|
| `spots_words` | `unicode61 remove_diacritics 2`, `prefix='2 3 4'` | titel, poster, tag, releasenaam, omschrijving (reacties in een eigen index) | Hele woorden en het begin van een woord |
| `spots_tri` | `trigram remove_diacritics 1` | titel, poster, tag, releasenaam | Delen van woorden, vanaf vier tekens |

**Werking:**
- Elke term moet voorkomen (AND).
- Termen van één tot drie tekens matchen alleen het begin van een woord, via `spots_words`.
- Termen van vier of meer tekens matchen overal in het woord, via `spots_tri`.
- De gekozen zoekvelden worden kolomfilters in FTS5 (`{title poster}: …`). Standaard is dat **alleen de titel**.
- Met `"exacte zin"` zoek je een woordgroep en met `-woord` sluit je een woord uit. `poster:`, `cat:`, `>4gb` en `<700mb` worden gewone filters.
- Sorteren gaat op relevantie (bm25 met gewichten per kolom), datum, grootte of aantal reacties.
- Filters (categorie, subcategorieën, datum, grootte, geverifieerd, erotiekregel) zijn gewone geïndexeerde kolommen en worden met de FTS-resultaten gecombineerd.
- Fragmenten komen uit `snippet()` van FTS5. Een spellingsuggestie verschijnt alleen bij nul resultaten, op basis van de woordenlijst (`fts5vocab`).

**Keuze voor jou:** de omschrijving zit bewust niet in de trigramindex. Daar vind je hele woorden en woordbegin, maar geen stukjes midden in een woord. Een trigramindex op omschrijvingen kost naar schatting meerdere GB extra en maakt importeren trager. Je kunt hem later aanzetten als je het mist.

**Doel:** 95% van de zoekopdrachten binnen 100 ms bij ruim een miljoen spots. Dit meten we met een synthetische dataset in de tests.

## 6. Retrieve en achtergrondtaken

**Taaksoorten** staan in `jobs`, en per soort draait er hoogstens één (afgedwongen in de database):

| Taak | Connections | Wanneer |
|---|---|---|
| Eerste retrieve | instelling "Eerste retrieve" | Na de wizard; daarna alleen opnieuw op verzoek van een beheerder |
| Onderhoud | instelling "Onderhoud" | Volgens het schema (standaard elke 15 minuten) en via "Nu ophalen" |
| Aanvullen | Onderhoud, laagste prioriteit | Op de achtergrond tot de gekozen grens; pauzeert tijdens het onderhoud |
| Opschonen | geen | Dagelijks: retentie, cache, `optimize` |

**Fasen van de eerste retrieve:** dezelfde als in het goedgekeurde voortgangsscherm.
1. **Startpunt bepalen:** binair zoeken op de `Date`-header via `XOVER`, met twee dagen marge.
2. **Headers ophalen** via `XOVER` in blokken van 20.000 artikelen, verdeeld over de connections.
3. **Volledige spots ophalen:** per spot één `HEAD`. Het `X-XML`-veld zit in de header, dus de body is niet nodig.
4. **Reacties** uit `free.usenet`, gekoppeld via de `References`-header.
5. **Moderatie en spammeldingen** uit `free.willey` en de delete-commando's van moderators.
6. **Zoekindex controleren:** `integrity-check` plus de statistieken voor de query-planner.

**Betrouwbaarheid:**
- Een checkpoint (groep en artikelnummer) wordt opgeslagen **in dezelfde transactie** als de spots van dat blok. Na een crash of herstart gaat Spot++ precies verder; niets dubbel en niets overgeslagen.
- De installatie wordt pas als voltooid gemarkeerd als alle fasen geslaagd zijn. Een gedeeltelijke retrieve is nooit "geslaagd".
- Bij een fout gaat de taak op `failed` met de foutmelding van de server. De gebruiker kan hervatten vanaf het checkpoint of opnieuw beginnen.
- Weigert de server een verbinding (`502`), dan verlaagt de worker tijdelijk het aantal verbindingen en probeert hij het later opnieuw. Een time-out krijgt exponentiële back-off.

**Voortgang:** het percentage per fase is het aantal verwerkte artikelen gedeeld door de artikelreeks die de server bij `GROUP` opgeeft; dat is betrouwbaar. Het aantal spots is een telling zonder verwacht totaal. De snelheid is een glijdend gemiddelde, en de resterende tijd verschijnt pas als die stabiel is. De frontend leest bij het laden eerst een momentopname (`GET /api/retrieve/status`) en volgt daarna live via SSE. Zo blijft de status zichtbaar na een refresh of opnieuw inloggen.

**Afsluiten:** bij `SIGTERM` maakt de worker het lopende blok af, schrijft hij het checkpoint en sluit hij de verbindingen, binnen de 15 seconden die Docker standaard geeft.

## 7. Spotnet-details (gecontroleerd in de broncode van Spotweb)

- **Volledige spot:** ophalen met `HEAD <message-id>` en daarna `X-XML` en `X-XML-Signature` parsen. De RSA-handtekening controleert Spot++ met de sleutel van de poster. De moderatorsleutels staan op de Spotnet-wiki onder "Public Keys".
- **NZB en afbeelding:** de bodies van alle segmenten aan elkaar plakken, de escapes `=C`→`\n`, `=B`→`\r`, `=A`→`\0` en `=D`→`=` terugzetten, en bij een NZB daarna raw deflate uitpakken. Wordt bij de eerste vraag opgehaald en gecachet.
- **Reacties en meldingen plaatsen:**
  - Elke gebruiker krijgt een eigen RSA-sleutelpaar, versleuteld opgeslagen.
  - Het bericht wordt ondertekend.
  - Het message-ID moet een SHA1 hebben die met `0000` begint (hashcash). Dat kost in Go een fractie van een seconde.
  - Daarna volgt `POST` naar `free.usenet` of `free.willey`, via de hoofdserver of de aparte postserver.
- **Herkenning voor de Arr-stack:**
  - IMDb-ID (`tt\d{7,8}`) en TVDB- of TVMaze-ID uit de website en de omschrijving.
  - De releasenaam uit het bestandsnaamveld van het Subject. Ontbreekt dat, dan wordt hij samengesteld uit titel, jaar, resolutie, bron en codec, in dezelfde stijl als bij Spottarr.
  - Seizoen en aflevering uit de titel en de releasenaam (`S01E02`, `1x02`, "Seizoen 1").
  - De detailpagina laat zien wat er herkend is.

## 8. Newznab-API

- **Paden:** `/api` (de standaard die Prowlarr en de Arr-apps verwachten) en `/newznab/api` als alias.
- **Functies:**

  | Functie | Parameters |
  |---|---|
  | `t=caps` | geen sleutel nodig |
  | `t=search` | `q`, `cat`, `maxage`, `limit` (max 100), `offset`, `extended`, `attrs` |
  | `t=tvsearch` | `q`, `tvdbid`, `tvmazeid`, `imdbid`, `season`, `ep` |
  | `t=movie` | `imdbid`, `q` |
  | `t=music` | `artist`, `album`, `q` |
  | `t=book` | `author`, `title`, `q` |
  | `t=details` | |
  | `t=get` | geeft de NZB terug |

  Uitvoer in XML (standaard) of JSON (`o=json`). Fouten volgen de Newznab-codes en komen terug met HTTP 200.
- **Zoeken via de API:** gebruikt titel en releasenaam. Zoeken op ID gaat via `spot_ids`, zonder externe calls naar IMDb.
- **Attributen:** `category`, `size`, `guid`, `poster`, `usenetdate`, `comments`, `grabs`, `imdb`, `tvdbid`, `season`, `episode`, `resolution`, `language`, `subs`.
- **Categorieën:** de mapping uit het prototype, inclusief 6000 XXX. Erotiek komt alleen mee als de categorie wordt gevraagd en de sleutelhouder het recht heeft.
- **Sleutels:** per gebruiker, 32 willekeurige bytes. Opgeslagen als SHA-256-hash, met rate limiting per sleutel. Query strings komen nooit in de logs.

## 9. Downloadclients

- **SABnzbd:** `mode=addfile` met het NZB-bestand, `cat` en `nzbname`. De voortgang komt uit `mode=queue` en `mode=history`.
- **NZBGet:** JSON-RPC `append` met de NZB in base64, de categorie en de naam. De voortgang komt uit `listgroups` en `history`.
- **Uitlezen:** elke 2 seconden zolang iemand de downloads bekijkt (via het aantal SSE-abonnees), anders eens per minuut voor de eindstatus.
- **Incognito:** de opdracht gaat normaal naar de client. Spot++ legt geen record vast in `downloads` of `views`, en het verzoek wordt niet gelogd. De bevestiging houdt Spot++ alleen in het geheugen bij, zonder titel.

## 10. Beveiliging

| Onderwerp | Maatregel |
|---|---|
| Eerste installatie | **Setup-token**: bij een lege installatie zet Spot++ een eenmalige code in de containerlogs, en die vraagt stap 1 van de wizard. Zo kan niemand anders op je netwerk eerder beheerder worden. |
| Wachtwoorden | Argon2id (64 MB, 3 iteraties, parallel 2). Minimaal 12 tekens. |
| Sessies | Token van 256 bits; in de database staat alleen de hash. Cookie `HttpOnly`, `Secure` (achter HTTPS), `SameSite=Lax`. Na een wachtwoordwijziging worden andere sessies afgemeld. |
| CSRF | Elke wijzigende API-call vraagt een `X-CSRF-Token`-header die aan de sessie gebonden is. |
| Rate limiting | Inloggen per IP en gebruiker (5 pogingen, daarna 5 minuten blokkade), de API per sessie, Newznab per sleutel. Met `X-Forwarded-For` alleen van ingestelde proxies. |
| Geheimen | AES-256-GCM met een sleutel uit `/run/secrets/spotpp_master_key`. Ontbreekt die, dan maakt Spot++ een sleutel aan in `/data/keys` en waarschuwt het. Geheimen gaan nooit terug naar de browser; alleen "ingesteld / niet ingesteld". |
| XSS | Omschrijvingen en reacties zijn onbetrouwbaar. De server zet UBB om naar een vaste set toegestane HTML (b, i, u, br, p, links met `rel=noopener nofollow`) en de rest wordt weggeschreven. Daarbovenop komt een strikte CSP. |
| SQL | Alleen parameters. FTS-termen gaan door de eigen parser, nooit rauw de query in. |
| Privacy | Afbeeldingen komen uit de eigen cache, dus de browser van de gebruiker maakt geen externe verzoeken. Logs bevatten geen zoektermen, titels of API-sleutels. |
| Rechten | Rollen (beheerder, gebruiker, alleen lezen, alleen API) plus rechten per gebruiker. Elke API-route controleert server-side. |
| Container | Draait zonder root (PUID/PGID). De secret is alleen-lezen. |

## 11. Frontend

- Svelte 5 met runes en een eigen kleine router, zoals in Afterfeed. Er komt geen SvelteKit, omdat Go de server is.
- Componenten volgen het prototype: schil (zijbalk, iconenrail, tabbalk), zoekbalk met suggesties, filterbalk en filterpaneel, resultatenrij, preview, detail, wizard, dialoog en blad, toasts.
- **i18n:** `nl.json` en `en.json` met sleutels. De server stuurt foutcodes en de frontend vertaalt die. Een test faalt als een sleutel in een van de twee talen ontbreekt.
- Een getypeerde API-client met een store voor SSE die na een verbroken verbinding automatisch opnieuw verbindt.
- Geist en Geist Mono worden zelf meegeleverd; er zijn geen externe fonts of CDN's.
- Breakpoints 1024 en 720 px, de sneltoetsen uit het prototype, en focusbeheer voor dialogen.

## 12. Testen

| Niveau | Wat |
|---|---|
| Unit | Parsers met echte spot-voorbeelden als fixtures, decodering, handtekeningen, de zoekparser en query-opbouw, categoriemapping, crypto |
| Integratie | Nep-NNTP-server in Go: eerste retrieve, hervatten na een geforceerde stop, foutcodes, `502`-afhandeling, reacties plaatsen |
| Newznab | Vaste XML-uitvoer als referentie, plus een CI-job met een echte **Prowlarr**-container die `caps` en een zoekopdracht test |
| End-to-end | Playwright op desktop, tablet en telefoon: wizard, zoeken, downloaden (met een nep-SABnzbd), incognito |
| Prestaties | Synthetische dataset van 1,5 miljoen spots: zoeklatentie, importsnelheid, geheugengebruik |
| Container | Starten vanaf een leeg volume, herstart tijdens de retrieve, migratie met back-up, health check |

## 13. Bouwvolgorde fase 6

Elke mijlpaal wordt getest, levert een `:dev`-image op en wordt aan jou gemeld.

1. **Fundament:** database, migraties, secrets, gebruikers, sessies, setup-token, wizard (zonder retrieve).
2. **Spotnet binnenhalen:** NNTP-client, parsers, eerste retrieve met het voortgangsscherm, hervatten, onderhoud.
3. **Browser:** zoeken en filters, resultatenlijst, detailpagina, afbeeldingen, reacties lezen, overzicht.
4. **Gebruikersfuncties:** downloadclients, downloadgeschiedenis met voortgang, kijkgeschiedenis, favorieten, opgeslagen zoekopdrachten, incognito.
5. **Newznab en de Arr-stack:** API, sleutels, het scherm Arr & API, de Prowlarr-test.
6. **Community en beheer:** reacties plaatsen, melden, gebruikersbeheer, alle instellingen, help, volledige vertaling.
7. **Afronden:** beveiligingsreview, prestatietest, documentatie en release `v0.1.0`.

## 14. Beslissingen voor jou

1. **Trigramindex op omschrijvingen:** mijn voorstel is nee, met de mogelijkheid hem later aan te zetten (zie §5).
2. **Setup-token in de containerlogs:** mijn voorstel is ja.
3. **De rest van dit document:** akkoord, of wil je iets anders?
