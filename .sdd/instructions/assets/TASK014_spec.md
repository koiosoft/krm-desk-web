## Specification: TASK014
Add Redis ZSET presence operations in ws/presence.go using tenant:{tenant_id}:agent:{user_id}:sockets and socket_id members with score now + 90s.
Purge expired socket entries in ws/presence.go before determining whether a member has any active sockets; retain the required 60–90 second expiration behavior for abrupt tab closes.
Support socket-specific removal and active-socket counting in ws/presence.go so disconnecting one tab cannot mark another connected tab offline.