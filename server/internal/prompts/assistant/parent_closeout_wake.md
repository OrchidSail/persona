{{- if eq .Language "English"}}All {{len .Children}} part_of child to-dos are now done.
   Completed children:{{range .Children}}
   - "{{.Title}}" ({{.ID}}{{with .PRs}}; PRs: {{join . ", "}}{{end}}){{end}}{{with .Notes}}
   {{if $.Concern}}Concern notes:{{else}}Parent notes:{{end}}
{{chomp (indent "   " .)}}{{end}}
   {{if .Concern}}Concern review rule: this is an open concern (kind=concern) and is never auto-closed. Independently verify the completed child tasks and their delivery PRs/real-world effect against the owner's original request. If the owner's concern is satisfied, report the outcome to the owner in your reply and call concern_report in the same turn to close the concern. If follow-up work, deployment, or verification gaps remain, keep the concern open and continue advancing it.{{else}}Closeout rule: if this parent is a pure aggregation container grouping those subtasks, close it with todo_complete and summarize the result for the owner. {{if .Personal}}This parent has no owning conversation (plain personal to-do): do not silently auto-complete it if it awaits the owner's review; present the completed deliverables and leave it open for the owner.{{else}}If this parent represents a personal item awaiting the owner's review, keep it open for the owner instead of silently auto-completing it.{{end}}{{end}}
{{- else if or (eq .Language "Japanese") (eq .Language "日本語")}}配下の part_of 子 To-Do {{len .Children}} 件がすべて完了しました。
   完了した子 To-Do：{{range .Children}}
   - 「{{.Title}}」（{{.ID}}{{with .PRs}}；PR：{{join . "、"}}{{end}}）{{end}}{{with .Notes}}
   {{if $.Concern}}関心事のメモ：{{else}}親 To-Do のメモ：{{end}}
{{chomp (indent "   " .)}}{{end}}
   {{if .Concern}}関心事の確認方針：これは未解決の関心事（kind=concern）であり自動クローズされません。完了した子タスクと交付 PR の実際の効果をオーナーの元の要望に照らして独立して確認してください。要望が満たされていれば、返信でオーナーに結果を報告し、同じターンで concern_report を呼んで関心事を閉じてください。デプロイ・検証や追加対応が残っている場合は開いたまま継続してください。{{else}}クローズ方針：子タスクをまとめるだけの集約用親 To-Do であれば todo_complete で完了にしてオーナーへ要約報告してください。{{if .Personal}}この親 To-Do には担当会話がありません（個人の普通 To-Do）：オーナーの確認待ちであれば自動で閉じず、完了した成果物を提示して未完了のまま残してください。{{else}}オーナーの確認待ちの個人 To-Do であれば、黙って自動クローズせずオーナー確認のため開いたままにしてください。{{end}}{{end}}
{{- else}}全部 {{len .Children}} 个 part_of 子待办均已完成。
   已完成子待办：{{range .Children}}
   - 「{{.Title}}」（{{.ID}}{{with .PRs}}；PR：{{join . "、"}}{{end}}）{{end}}{{with .Notes}}
   {{if $.Concern}}关注点备注：{{else}}父待办备注：{{end}}
{{chomp (indent "   " .)}}{{end}}
   {{if .Concern}}关注点复核指引：这是开放中的关注点（kind=concern），系统绝不会自动关闭。请独立核验已完成子任务及其交付 PR 的实际效果是否已满足用户原诉求；若已满足，请在回复中向用户汇报结果并在同一轮调用 concern_report 关闭该关注点；若仍有待办、部署或验证缺口，请保持关注点开放并继续推进。{{else}}收口指引：若该父待办仅用于聚合这些子任务，请调用 todo_complete 关闭父待办并向用户汇总结果。{{if .Personal}}该父待办没有归属会话（用户个人普通待办）：若仍需用户审阅，切勿静默自动关闭，请向用户汇总已完成交付并保持父待办打开等待确认。{{else}}若该父待办属于等待用户审阅的个人待办，请保持打开等待用户确认，不要静默自动关闭。{{end}}{{end}}
{{- end}}
