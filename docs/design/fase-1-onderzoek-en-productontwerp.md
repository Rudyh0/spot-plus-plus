# Spot++ — Fase 1: onderzoek en productontwerp

_Stand: 2 december 2026 · status: **visueel ontwerp goedgekeurd** (fase 3 afgerond op 2 dec 2026, 00:02). Volgende stap: fase 4, GitHub en GHCR inrichten._

## 1. Samenvatting

- **Advies: zelf opnieuw bouwen**, geen fork. Geen enkele bestaande codebase dekt het gevraagde. Spotweb (PHP) en Spottarr (C#) zijn wel waardevol als **naslag** voor het protocol: de parsing, de categorieën, het vinden van een startpunt en de Newznab-mapping. Spottarr heeft een MIT-licentie en Spotweb een BSD-achtige licentie, dus waar dat nodig is mogen we logica overnemen, mét bronvermelding.
- **Eén container is haalbaar** met een ingebouwde SQLite-database (WAL-modus) en FTS5-zoekindexen. Meilisearch voegt te weinig toe om een tweede service te rechtvaardigen. De definitieve keuze maken we in fase 5.
- Het protocol zelf beperkt een aantal wensen, en dat heeft gevolgen voor het ontwerp. Het gaat om vier punten: het aantal beschikbare connections is niet uit te lezen, er is geen betrouwbaar totaal aantal spots, afbeeldingen staan zelf op Usenet en voor het plaatsen van reacties zijn postrechten en ondertekening nodig. Zie §4.
- De Newznab-API is de plek waar bestaande clients het vaakst tekortschieten. Arr-apps zoeken op IMDb- of TVDB-ID en op scene-releasenamen, terwijl spots door mensen geschreven titels hebben. Spot++ moet bij het binnenhalen al ID's en releasenamen uit de spot halen (§5).

## 1a. Besluiten na feedbackronde 1 (1–2 december 2026)

Waar deze besluiten afwijken van de rest van dit document, gelden de besluiten.

1. **Mobiel moet altijd goed werken.** Er komen drie lay-outs:
   - Desktop: zijbalk van 232 px.
   - Tablet (tot 1024 px): een smalle rail met alleen iconen.
   - Telefoon (tot 720 px): een tabbalk onderaan (Overzicht, Bladeren, Opgeslagen, Downloads, Meer), net als in Afterfeed. "Meer" opent een blad met de retrieve-status en de overige pagina's. Op de telefoon worden dialogen en filters bladen die vanaf onderen openen, en schuiven de filterknoppen horizontaal. Gecontroleerd: op 390, 820 en 1440 px loopt op geen enkel scherm iets buiten beeld.
2. **Connections:** Spot++ toont niet hoeveel connections er beschikbaar zijn en test dat ook niet. Er zijn alleen twee instelbare waarden:
   - **Eerste retrieve**: standaard 20.
   - **Onderhoud**: standaard 4. Dit aantal wordt gebruikt voor alles na de eerste retrieve.

   Beide waarden zijn in de wizard en in de instellingen aan te passen.
3. **Zoeken is strikt.** Een resultaat bevat altijd letterlijk elke zoekterm. Er zijn geen fuzzy treffers die de lijst vervuilen; het Spotweb-probleem met "Spangas" mag niet voorkomen.
   - Gedeeltelijke woorden mogen vanaf vier tekens. Kortere termen tellen alleen aan het begin van een woord.
   - Bij nul resultaten mag Spot++ een spelling voorstellen, maar het toont geen resultaten zonder de zoekterm.
   - Staat de term niet in de titel, dan toont de rij een fragment met de plek waar de term wel staat.
4. **Zoekvelden zijn instelbaar** (eis voor het eindproduct, geen mockup gevraagd).
   - Standaard zoekt Spot++ **alleen in de spottitel**.
   - Andere velden zijn per zoekopdracht aan te zetten: spotter/poster, tag, omschrijving, releasenaam en eventueel reacties. De gebruiker kan zijn standaardkeuze opslaan in de voorkeuren.
   - Opgeslagen zoekopdrachten bewaren de gekozen velden. De Newznab-API zoekt in titel en releasenaam, zodat de Arr-matching niet verandert.
   - Technisch krijgt elk veld een eigen kolom in de FTS-index, zodat je per veld kunt zoeken zonder dat het trager wordt.
   - Let op: het huidige prototype zoekt nog in alle velden. Dat passen we aan bij de bouw.
5. **Erotiek** wordt standaard geïmporteerd.
   - Het verschijnt in de eigen categorie (Beeld › Erotiek) en bij zoeken.
   - Het verschijnt niet in het overzicht en in algemene lijsten, tenzij een gebruiker dat zelf aanzet. Afbeeldingen kunnen worden vervaagd; dat staat standaard aan.
   - Een beheerder kan het per gebruiker uitzetten.
6. **Posten via een aparte server** blijft een optie, in de wizard en in de instellingen. De verbindingstest laat zien of de hoofdprovider posten toestaat.
7. **Eerste retrieve:** de gebruiker kiest een periode, waarna Spot++ oudere spots op de achtergrond aanvult. Akkoord.
8. **Techniek: zo snel mogelijk.** Voorlopige keuze, formeel vast te leggen in fase 5:
   - Backend in **Go**: gecompileerd, lichte goroutines voor parallelle NNTP-verbindingen, één statisch binary en een klein image.
   - Frontend in **Svelte 5**: kleinere bundel en minder runtime-werk dan React.
   - **SQLite (WAL) met FTS5**.

   Dit is dezelfde stack als Afterfeed. Rust zou alleen marginaal sneller zijn, omdat het netwerk en de database de echte grens bepalen.

## 2. Bestaande oplossingen

| | Spotweb | Spottarr | SpotNAS |
|---|---|---|---|
| Stack | PHP; MySQL, PostgreSQL of SQLite | C#/.NET; SQLite (standaard), PostgreSQL (experimenteel) | Onbekend (geen broncode gepubliceerd); SQLite |
| Webinterface | Ja; tabelweergave, sinds 2026 ook een 'modern'-thema | Nee; alleen Newznab plus een beheer-API | Ja; zoeken, details, reacties, NZB-bestandslijst |
| Newznab | Ja; voor een filmzoekopdracht zoekt Spotweb de titel op bij IMDb en zoekt dan op tekst | Ja; daarop is het hele project gericht | Niet vermeld |
| Gebruikers | Ja; groepen en rechten | Nee; alleen een API-sleutel | Ja; per gebruiker lijsten, opgeslagen zoekopdrachten en een blacklist |
| Configuratie | `install.php` plus de database; retrieve via cron | Environment-variabelen | `config.toml` plus de webinterface |
| Onderhoud | Actief (commits in november 2026) | Actief (release 1.20) | Actief (Docker Hub-image, versie 0.26) |

**Wat we overnemen:** de categorieboom en de subcategorieën van Spotweb, het idee van Spottarr om het startpunt van een eerste retrieve op datum te zoeken via een binaire zoektocht over artikelnummers, en FTS5 als zoekbasis. Die keuze maakt Spottarr ook.
**Wat we bewust anders doen:** geen tabelweergave, geen configuratie via `.env`, geen afhankelijkheid van cron, en zoeken op ID's in plaats van titels opzoeken bij IMDb.
**Let op:** SpotNAS lijkt qua doel sterk op Spot++. Het onderscheid van Spot++ zit in de Newznab-integratie, de zoekervaring, de incognitomodus en de wizard met de eerste retrieve.

## 3. Hoe Spotnet werkt (gecontroleerd)

Spotnet gebruikt vier Usenet-groepen:

| Groep | Inhoud |
|---|---|
| `free.pt` | Spots (headers) |
| `alt.binaries.ftd` | NZB's en afbeeldingen |
| `free.usenet` | Reacties |
| `free.willey` | Spammeldingen |

- **Header:** `Subject: Titel | Tag | Bestandsnaam`. Het `From`-veld bevat de nickname, de sleutel van de poster, de categorie, de subcategorieën, de grootte, de datum en een handtekening. Dat volstaat voor de lijstweergave en de filters.
- **Volledige spot:** de `X-XML`-header bevat de omschrijving, de website, de verwijzing naar de afbeelding en de verwijzing naar de NZB (message-ID's). Om op omschrijving te kunnen zoeken, moet Spot++ dus per spot één extra artikel ophalen. Dat is de grootste kostenpost van de eerste retrieve.
- **Categorieën:** vier hoofdcategorieën: 1 Beeld, 2 Geluid, 3 Spellen en 4 Applicaties. Per categorie zijn er velden Z (type), A (formaat), B (bron), C (taal) en D (genre), en dezelfde code betekent per hoofdcategorie iets anders. Een aantal codes is verouderd en verbergen we in de filters.
- **Moderatie:** moderatorsleutels kunnen spots intrekken met een delete-commando. Spammeldingen komen uit `free.willey`.
- **Reacties plaatsen:** Spotweb ondertekent reacties met een RSA-sleutel per gebruiker. Daarnaast moet de SHA1 van het message-ID beginnen met `0000` (hashcash, enige seconden CPU-werk). Ook moet de Usenet-provider postrechten geven.

## 4. Gevolgen voor de wensen

1. **"Toon hoeveel connections beschikbaar zijn":** NNTP heeft geen commando dat het maximum van je abonnement teruggeeft. Mijn voorstel: de gebruiker vult het maximum van zijn abonnement in, en Spot++ biedt een knop **"Test verbindingen"**. Die opent N verbindingen tegelijk en laat zien hoeveel daarvan slagen. Bij de eerste die de server weigert, meldt Spot++ de foutcode, bijvoorbeeld `502 too many connections`. Zo is het getoonde aantal gemeten en niet verzonnen. Het mockupscherm werkt al zo.
2. **Eerlijke voortgang:** het commando `GROUP` geeft de reeks artikelnummers. Daarmee is het percentage **doorlopen berichten** betrouwbaar te berekenen. Het eindtotaal aan **spots** is vooraf onbekend, omdat niet elk bericht een geldige spot is. De mockup toont daarom een percentage per fase en het aantal opgehaalde spots als telling, zonder verwacht totaal.
3. **Afbeeldingen:** dit zijn meestal Usenet-artikelen en geen URL's. Ze lokaal cachen is daarom vrijwel noodzakelijk, omdat elke afbeelding anders een NNTP-verzoek kost. Mijn voorstel: afbeeldingen pas ophalen bij de eerste weergave, verkleinen naar twee formaten (thumbnail en detail) en in het volume opslaan, met een instelbaar maximum.
4. **Duur van de eerste retrieve:** de volledige historie ophalen kan lang duren. Mijn voorstel: de wizard vraagt een **startdatum**, met als standaard 12 maanden terug. Daarna kan Spot++ de oudere historie op de achtergrond aanvullen terwijl de app al bruikbaar is. Dit is optioneel; jouw eis "pas naar het dashboard na de eerste retrieve" blijft gelden voor de gekozen periode.
5. **Database-stap in de wizard:** bij de ingebouwde database is er niets in te vullen. De stap wordt daarom **"Opslag en beveiliging"**: een controle van het volume, van de schrijfrechten en van de encryptiesleutel (Docker-secret). Een externe PostgreSQL blijft een optie onder "Geavanceerd".
6. **Incognitomodus:** Spot++ kan alleen de eigen opslag beheersen. De downloadclient (SABnzbd/NZBGet), de Usenet-provider en een eventuele reverse proxy loggen zelf. De UI zegt dat expliciet (§7).

## 5. Newznab en de Arr-stack

- **Endpoints:** `t=caps`, `search`, `tvsearch` (`season`, `ep`, `tvdbid`, `imdbid`), `movie` (`imdbid`), `music` (`artist`, `album`), `book` (`author`, `title`), `details` en `get`. Parameters: `q`, `cat`, `limit`, `offset`, `maxage`, `extended`, `attrs`, `o=json`. Een fout komt als XML-body met HTTP 200 (codes 100–910).
- **Attributen per resultaat:** `size`, `category`, `guid`, `poster`, `usenetdate`, `comments`, en waar bekend `imdb`, `tvdbid`, `season`, `episode`, `resolution`, `subs`, `language`.
- **Categoriemapping** (voorbeeld): Beeld/Film met A6 Bluray of A9 x264 en een HD-bron wordt `2040` Movies HD; A15 UHD wordt `2045`; Beeld/Serie wordt `5040`/`5045`/`5030`; Geluid met FLAC/lossless wordt `3040`; Boek/ePub wordt `7020`; Spellen per platform `1000`/`4050`; Applicaties `4000`. De volledige tabel volgt in fase 5.
- **De kern van goede matching:** bij het binnenhalen extraheren we de IMDb-ID (uit de website-link of de omschrijving), een releasenaam (uit het bestandsnaamveld van het Subject of de NZB-bestandsnamen) en seizoen/aflevering. Dan kan Radarr op `imdbid` zoeken in plaats van op tekst. De extractie is zichtbaar op de detailpagina, zodat je kunt zien waarom iets wel of niet matcht.
- **Sleutels:** één API-sleutel per gebruiker, opnieuw te genereren, alleen gehasht opgeslagen en één keer volledig getoond. Een aparte, alleen-lezen "indexer-gebruiker" voor Prowlarr is aan te raden; Spotweb raadt dat ook aan.

## 6. Schermen en navigatie

**Buiten de app:** inloggen, de installatiewizard (Welkom → Beheerder → Opslag & beveiliging → Spotnet-server → Connections → Retrieve-bereik → Downloadclient (overslaan mogelijk) → Taal & overig → Controle) en de initiële retrieve.

**Zijbalk (232 px):** Overzicht · Bladeren · Favorieten · Opgeslagen zoekopdrachten · Downloads · Geschiedenis — met daaronder een categorieboom met aantallen, een retrieve-kaart (laatste retrieve, status, "Nu ophalen") en Instellingen. Beheerders zien daarnaast Gebruikers en Arr & API. Help zit onderaan.

**Topbalk:** een globale zoekbalk (`/`), een incognitoschakelaar en een accountmenu.

**Toetsenbord:** `/` zoeken · `j`/`k` door resultaten · `Enter` openen · `Spatie` snelle preview · `d` downloaden · `f` favoriet · `g o` overzicht · `g b` bladeren · `Shift+I` incognito · `?` alle sneltoetsen.

## 7. Ontwerpkeuzes

- **Afkomstig uit Afterfeed:** de neutrale grijzen (`#111214` / `#18191c` / `#222327`), Geist, 15 px basistekst, radius 10/12/16 px, de zijbalk van 232 px met een voortgangskaart, een primaire knop in "inkt" (wit in de donkere modus), segmented controls, pills en de stapindeling van de wizard (eyebrow, kop en uitleg, inhoud, voettekst).
- **Eigen identiteit:** het accent is **cyaan/teal** in plaats van het blauw van Afterfeed. Het logo is een stip ("spot") met `++`. De donkere modus is de standaard en dichter opgezet, met rijen van 64 px, tabulaire cijfers en Geist Mono voor ID's en sleutels.
- **Zoekresultaten als hybride rijen:** een poster van 44×64 links, dan de titel met subtitel (tag · poster), chips voor formaat, bron en taal, en rechts in vaste kolommen de grootte, de datum en het aantal reacties. Downloaden en favoriet maken verschijnen bij hover of focus. Er zijn twee dichtheden: compact en ruim.
- **Zoeken:** er wordt gezocht tijdens het typen, met gedeeltelijke termen en tolerantie voor tikfouten. Treffers worden gemarkeerd. Er is een syntax voor ervaren gebruikers (`poster:`, `cat:`, `>4gb`, `-cam`, `"exact"`), en alles wat via die syntax kan, kan ook met de filterpills. De filterbalk staat altijd zichtbaar boven de resultaten. Het volledige filterpaneel schuift van rechts in.
- **Incognito:** bij gebruik krijgt de topbalk een duidelijke gestreepte rand en het label "Incognito". Een download vanuit incognito vraagt altijd om een (nieuwe) naam. Spot++ legt dan alleen vast wat technisch nodig is: de opdracht naar de downloadclient en een anonieme teller voor rate limiting. Kijk- en downloadgeschiedenis en activiteit worden niet vastgelegd, en serverlogs bevatten geen titel of spot-ID. Een tekst in de dialoog legt uit wat de downloadclient zelf wel bewaart.

## 8. Voorlopige technische richting (beslissing in fase 5)

- **Eén container:** de backend, de worker en de frontend in één proces of image, met een volume op `/data`. De encryptiesleutel komt uit `/run/secrets/spotpp_master_key`. Ontbreekt die, dan genereert Spot++ een sleutel in het volume en toont het een waarschuwing.
- **SQLite met WAL en FTS5:** twee indexen. De `unicode61`-tokenizer met prefixmatching zoekt op woorden, `trigram` dekt gedeeltelijke termen en tikfouten. SQLite heeft maar één schrijver tegelijk, maar dat past bij één retrieve-worker en enkele gebruikers.
- **PostgreSQL** alleen als optie voor wie die database al draait. Er komt geen tweede container in de standaardinstallatie.
- **Achtergrondtaken:** een eigen worker met een persistente takentabel en checkpoints per artikelnummer. Daardoor is een herstart van de container te hervatten, en voorkomt een lock dat er twee retrieves tegelijk lopen. Statusupdates gaan naar de browser via Server-Sent Events.
- **Backend: Node/TypeScript of Go?** Je noemde React met Node/TS. Afterfeed draait op Go, Svelte en SQLite FTS5 in één container. Die pijplijn (Dockerfile, release-workflow, GHCR) heb je dus al werkend. Go is sterk in parallelle NNTP-verbindingen en levert één statisch binary op. Node/TS deelt types met de frontend. Ik leg beide opties in fase 5 naast elkaar.

## 9. Fase 2: interactief prototype

Het prototype staat op https://claude.ai/artifact/TQ36bEWQoewaUX8Dqo2zKx. Het heeft alle 17 schermen, en zoeken, filters, sneltoetsen, de wizard, de voortgang van de eerste retrieve, incognito en downloads zijn klikbaar. Rechtsonder zit een schermnavigator met extra toestanden: lege resultaten, een mislukte retrieve, de weergave als gewone gebruiker en de lichte modus.

## 10. Open vragen

De vragen uit ronde 1 zijn beantwoord; zie §1a. Nog open: wil je naast de donkere modus ook een lichte modus? Het prototype heeft beide.
