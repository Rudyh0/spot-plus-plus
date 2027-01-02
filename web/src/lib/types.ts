// Types of the API responses.

export interface User {
  id: number
  username: string
  display_name: string
  role: 'admin' | 'user' | 'readonly' | 'api'
  perm_overrides: Record<string, boolean>
  prefs: Prefs
  perms: Record<string, boolean>
  created_at: number
  last_active: number
  prev_visit: number
  disabled: boolean
  has_password: boolean
  pw_changed_at: number
  admin: boolean
}

export interface Prefs {
  language?: 'nl' | 'en'
  theme?: 'dark' | 'light' | 'system'
  density?: 'comfy' | 'dense'
  sort?: string
  shortcuts?: boolean
  adult_overview?: boolean
  blur_adult?: boolean
  track_views?: boolean
  track_downloads?: boolean
  dim_seen?: boolean
  ask_name?: boolean
  search_fields?: string[]
  recent_searches?: string[]
  fav_view?: 'grid' | 'list'
}

export interface Bootstrap {
  version: string
  has_users: boolean
  setup_complete: boolean
  setup_stage: string
  language: 'nl' | 'en'
  user: User | null
  csrf?: string
  client?: 'none' | 'sabnzbd' | 'nzbget'
  client_categories?: string[]
  /** Whether film and series downloads can also go to Radarr/Sonarr. */
  arr?: { radarr: boolean; sonarr: boolean }
  client_web_url?: string
}

export interface Option {
  code: string
  en: string
  nl: string
  types: string[] | null
}
export interface Field {
  letter: string
  en: string
  nl: string
  options: Option[]
}
export interface HeadCategory {
  id: number
  en: string
  nl: string
  types: Option[]
  fields: Field[]
}
export interface Catalog {
  categories: HeadCategory[]
  newznab: { ID: number; Name: string; Parent: number }[]
  fields: string[]
}

export interface Spot {
  id: number
  message_id: string
  title: string
  tag: string
  poster: string
  spotter_id: string
  category: number
  z: string
  type: string
  subcats: string[]
  size: number
  stamp: number
  verified: boolean
  adult: boolean
  full_state: number
  has_image: boolean
  comments: number
  rating: number
  reports: number
  newznab_cat: number
  release: string
  imdb?: string
  tvdb?: number
  tvmaze?: number
  season: number
  episode: number
  year?: number
  resolution?: string
  seen: boolean
  favorite: boolean
  new: boolean
  snippet?: { field: string; text: string }
}

/** What Radarr or Sonarr decided about a spot that was offered to it. */
export interface Offer {
  app: 'radarr' | 'sonarr'
  spot_id: number
  title: string
  state: 'approved' | 'not_fetched' | 'waiting' | 'rejected' | 'unknown' | 'unreadable' | 'failed'
  reasons: string[]
  at: number
}

export interface SpotDetail extends Spot {
  description_html: string
  website: string
  filename: string
  image: { url?: string; segments?: string[]; w?: number; h?: number }
  nzb_segments: string[]
  added_at: number
}

export interface Download {
  id: number
  spot_id: number
  title: string
  name: string
  client: string
  category: string
  status: 'queued' | 'downloading' | 'postprocessing' | 'completed' | 'failed' | 'sent' | 'removed' // removed: only in a live update, the entry is gone
  progress: number
  has_progress: boolean
  size: number
  error: string
  created_at: number
  finished_at: number
}

export interface IncognitoJob {
  ref: string
  client: string
  status: string
  progress: number
  at: number
}

export interface Phase {
  name: string
  state: 'wait' | 'run' | 'done' | 'skipped' | 'failed'
  done: number
  total: number
  unit: string
  found: number
  step?: string
}

export interface Progress {
  job_id: number
  kind: string
  status: string
  trigger: string
  phases: Phase[]
  current: number
  spots: number
  full: number
  comments: number
  reports: number
  removed: number
  rate: number
  eta: number
  percent: number
  checkpoint: number
  group: string
  start_stamp: number
  start_article: number
  target: number
  started_at: number
  updated_at: number
  finished_at: number
  error: string
  error_code: string
  log: { at: number; key: string; args?: Record<string, unknown> }[]
}

export interface RetrieveSummary {
  kind: string
  status: string
  percent: number
  spots: number
  comments: number
  started_at: number
  finished_at: number
  error_code: string
  trigger: string
  conns: number
}

export interface SavedParams {
  fields?: string[]
  types?: string[]
  subcats?: string[]
  min_size?: number
  max_size?: number
  max_age_days?: number
  sort?: string
  verified?: boolean
}

export interface SavedSearch {
  id: number
  name: string
  query: string
  params: SavedParams
  last_run: number
  created_at: number
  position: number
  new_count: number
}

export interface HistoryItem extends Spot {
  at: number
}

export interface UpdateStatus {
  version: string
  commit: string
  channel: 'stable' | 'beta' | 'dev'
  enabled: boolean
  latest: string
  available: boolean
  url: string
  checked_at: number
  error: string
}
