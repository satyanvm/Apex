begin;
create table if not exists site_visitors (
    visitor_key text primary key,
    member_id text references members(id) on delete cascade,
    first_seen timestamptz not null default now(),
    last_seen timestamptz not null default now(),
    page_views bigint not null default 1,
    last_page text not null
);
alter table site_visitors enable row level security;
create index if not exists site_visitors_recent on site_visitors(last_seen desc, visitor_key);
commit;
