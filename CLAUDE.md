# Spot++ — werkafspraken

Spot++ is een moderne Spotnet-webclient en Newznab-indexer in één Docker-container. Eigenaar: Rudyh0. Communiceer in het Nederlands.

## Fasen (niet zelfstandig naar een volgende fase)

1. Onderzoek en productontwerp: afgerond.
2. Interactieve mockups: afgerond (`docs/design/prototype.html`).
3. Goedkeuring van het ontwerp: visueel goedgekeurd op 2 december 2026.
4. GitHub en GHCR inrichten: afgerond op 2 december 2026 (eerste `:dev`-image gepubliceerd).
5. Technische architectuur: goedgekeurd op 2 december 2026 (`docs/design/fase-5-architectuur.md`), met het advies: geen trigramindex op omschrijvingen, setup-token in de containerlogs.
6. Volledige ontwikkeling: bezig (zonder tussentijdse mijlpalen, op verzoek van de eigenaar).
7. Testen en opleveren.

## Vaste besluiten (zie `docs/design/fase-1-onderzoek-en-productontwerp.md`, §1a)

- Het visuele ontwerp volgt het goedgekeurde prototype. Desktop, tablet en telefoon moeten altijd goed werken.
- **Zoeken is strikt**: een resultaat bevat altijd letterlijk elke zoekterm. Er zijn geen fuzzy treffers; een spellingsuggestie mag alleen bij nul resultaten. Standaard wordt alleen in de spottitel gezocht. Andere velden zijn per zoekopdracht aan te zetten en de keuze is als voorkeur op te slaan: poster/spotter, tag, omschrijving, releasenaam en reacties.
- **Connections**: er zijn twee instellingen, eerste retrieve en onderhoud. Er wordt geen beschikbaar aantal getoond of getest.
- **Erotiek**: wordt geïmporteerd en is zichtbaar in de eigen categorie en bij zoeken. In het overzicht en in algemene lijsten alleen als de gebruiker dat aanzet.
- **Geen geheimen in `.env` of de repository.** Gevoelige instellingen staan versleuteld in de database. De sleutel komt uit de Docker-secret `/run/secrets/spotpp_master_key`. Omgevingsvariabelen zijn er alleen voor deployment: `SPOTPP_DATA_DIR`, `SPOTPP_PORT` (standaard 8384, naast Spottarr op 8383), `PUID`, `PGID` en `TZ`.
- **Voorlopige stack**, formeel vast te leggen in fase 5: Go-backend, Svelte 5-frontend, SQLite (WAL) met FTS5, alles in één container.
- Nederlands en Engels via i18n; geen hardcoded gebruikersteksten.
- Geen schijnfunctionaliteit en geen verzonnen voortgang of aantallen.

## Werkwijze

- Werk op de branch `dev`; elke push daar publiceert de `:dev`-image. `main` is alleen voor releases en gaat pas na akkoord van de eigenaar.
- `go test ./...` en `npm run check` moeten slagen voordat je commit.
- Werk `CHANGELOG.md` bij onder "Unreleased".
- Releases: zie `CONTRIBUTING.md`.
