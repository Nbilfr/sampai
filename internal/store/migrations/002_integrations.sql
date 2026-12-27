-- Endpoints can now be a Discord channel or a Telegram chat. For those, url is
-- only a name such as discord:123; the token that gives access is in credential.
alter table endpoints
  add column kind text not null default 'webhook' check (kind in ('webhook', 'discord', 'telegram')),
  add column credential bytea,               -- sealed, see chat.Target
  add column place text not null default '', -- what the channel or chat calls itself
  add column hold_until timestamptz,         -- a rate limit, unrelated to failures
  add check ((kind = 'webhook') = (credential is null));

-- Places that send events to an app.
create table sources (
  id text primary key,                       -- part of the address, not a secret
  app_id text not null references apps on delete cascade,
  kind text not null check (kind in ('github')),
  secret bytea not null,
  old_secret bytea,
  old_secret_until timestamptz,
  last_at timestamptz,
  last_type text not null default '',
  last_repo text not null default '',
  rejected_at timestamptz,                   -- last request with a wrong signature
  created_at timestamptz not null default now(),
  unique (app_id, kind)
);

-- What a message says in one line, for lists. Empty for an app's own messages.
alter table messages add column title text not null default '';
