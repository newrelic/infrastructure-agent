# Integrations health

The agent can keep the latest health of every on-host integration (OHI) instance it runs, and serve it on the
[status API](status_api.md).

## Enable it

Both settings are needed:

```yaml
status_server_enabled: true
integrations_health_enabled: true
```

Or with environment variables: `NRIA_STATUS_SERVER_ENABLED=true` and `NRIA_INTEGRATIONS_HEALTH_ENABLED=true`.

When it is off, nothing is recorded and the endpoint isn't registered.

## Endpoint

| Request | Response |
|---|---|
| `GET /v1/status/health/integrations` | every config file: `{path: {index: entry}}` |
| `GET /v1/status/health/integrations?path=P` | one config file: `{index: entry}` |
| `GET /v1/status/health/integrations?path=P&index=I` | one instance: `entry` |

It answers `404` when the path, or the index within it, has no record, and `400` when `index` comes without `path`.

`path` is the integration's config file, and `index` is the 1-based position of the instance in that file.

```json
{
  "/etc/newrelic-infra/integrations.d/redis-config.yml": {
    "1": {
      "healthy": false,
      "status": "execution failed",
      "last_error": "exit status 1",
      "start_time_unix_nano": 1765536000000000000,
      "status_time_unix_nano": 1765536060000000000
    }
  }
}
```

| `status` | `healthy` | When |
|---|---|---|
| `execution successful` | true | the instance sent data |
| `execution failed` | false | the process failed to start, exited with an error, or timed out (`integration timed out after …`) |
| `reporting empty data` | false | every process exited cleanly without data; `last_error` holds the last invalid output, if any |
| `no integration execution recorded yet` | true | `when:` conditions unmet, or discovery matched nothing |

Errors are obfuscated before they are stored, and stderr is never stored.

## How records are kept

![Integrations health components](assets/integrations_health.png)

- Each run of an instance is a round. A failure sticks for the rest of the round. When a new round starts, late
  events of the previous one (for example the exit error of a process killed by the timeout) are dropped.
- All discovery matches of an instance share its record; `last_error` names the failing match.
- A config-protocol child reports under its parent's record. The parent's config request itself writes nothing, so
  it can't hide a child's failure. Until a child reports, the parent has no record.
- Deleting or reloading a config file removes its records. Writes from the integrations that were stopped are
  dropped, so they can't bring a record back.
- Records live in memory only and are cleared when the agent restarts.

## Troubleshooting

With `level: debug` under `log:` (see [log configuration](log_configuration.md)), look for:

- `component=integrations.health`: dropped writes of replaced rounds or stopped instances, and deleted records.
- `Integration timed out. Recording it as failed.` from the integration's runner.
