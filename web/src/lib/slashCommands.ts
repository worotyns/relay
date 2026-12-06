import { Code2, GitBranch, ListTodo, Mail, Minus, Table2, type LucideIcon } from 'lucide-react'

export interface SlashCommand {
  name: string
  label: string
  hint: string
  icon: LucideIcon
  insert: string
}

export const SLASH_COMMANDS: SlashCommand[] = [
  { name: 'todo', label: 'todo item', hint: '- [ ] task', icon: ListTodo, insert: '- [ ] ' },
  { name: 'code', label: 'code block', hint: '```', icon: Code2, insert: '```\n\n```' },
  {
    name: 'mermaid',
    label: 'mermaid diagram',
    hint: 'flowchart',
    icon: GitBranch,
    insert: '```mermaid\nflowchart LR\n  idea --> ship\n```',
  },
  { name: 'table', label: 'table', hint: '| a | b |', icon: Table2, insert: '| a | b |\n| --- | --- |\n|  |  |' },
  { name: 'mail', label: 'send email', hint: 'to, subject, body', icon: Mail, insert: '' },
  { name: 'divider', label: 'divider', hint: '---', icon: Minus, insert: '---' },
]
