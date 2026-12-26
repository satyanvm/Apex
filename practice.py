def topo_order(graph: list[dict[str, Any]]) -> list[str, dict[str, Any]]:

	by_key: dict[str, dict[str, Any]] = {}
	for n in graph:
		key = n.get("key")
		if not key:
			raise GraphError("node without a key")
		if key in by_key:
			raise GraphError("node already exists, duplicate key found")
		by_key[key] = n
	
	indeg: dict[str, int] = {k: 0 for k in by_key}
	dependents: list[str, list[str]] = {k: [] for k in by_key}

	for key, n in by_key.items():
		for dep in n.get("dependsOn") or []:
			if dep not in by_key:
				raise GraphError("Unknown dependency found")
			indeg[key] += 1
			dependents[dep].append(key)
	
	


    async def _run_piece_node(
        self,
        run_id: str,
        node: dict[str, Any],
        agent_id: str,
        upstream: dict[str, dict[str, Any]],
        run_input: dict[str, Any],
        extra: dict[str, Any] | None,
        timeout_s: float | None = None,
        attempt: int = 1,
    ):
        """prepare (our queue) → execute_piece (pieces queue) → record (our queue).

        A missing pieces worker is a run failure. The activity error is converted
        into the same failed-node result shape as local execution so the run row
        records the queue/provider reason before the workflow returns.
        """
        try:
            prep = await _activity(
                activities.prepare_piece_node,
                activities.PreparePieceInput(
                    run_id=run_id, node=node, agent_id=agent_id,
                    upstream=upstream, run_input=run_input, extra=extra or {},
                ),
                start_to_close_timeout=_IO_TIMEOUT,
                retry_policy=_NODE_RETRY,
            )
        except ActivityError as exc:
            return activities.RunNodeResult(
                failed=True, error=f"{node.get('type')}: {_activity_reason(exc)}"
            )

        if prep.mode == "execute":
            try:
                result = await _activity(
                    "execute_piece",           # by name: implemented by the Node worker
                    prep.payload,
                    task_queue=self._pieces_queue,
                    schedule_to_start_timeout=_PIECE_SCHEDULE_TO_START,
                    start_to_close_timeout=timedelta(seconds=timeout_s) if timeout_s else _PIECE_TIMEOUT,
                    retry_policy=RetryPolicy(maximum_attempts=1) if timeout_s else _PIECE_RETRY,
                )
                mode = "execute"
            except ActivityError as exc:
                timed_out = bool(timeout_s) and _is_timeout(exc)
                result = {
                    "ok": False,
                    "errorType": "Timeout" if timed_out else "PiecesWorkerUnavailable",
                    "error": (f"timed out after {timeout_s:g}s" if timed_out
                              else f"execute_piece failed: {_activity_reason(exc)}"),
                }
                mode = "execute"
        else:
            result, mode = prep.result, "trigger"

        return await _activity(
            activities.record_piece_result,
            activities.RecordPieceInput(
                run_id=run_id, node=node, agent_id=agent_id, result=result, mode=mode,
                attempt=attempt,
            ),
            start_to_close_timeout=_IO_TIMEOUT,
            retry_policy=_NODE_RETRY,
        )