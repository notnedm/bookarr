/** Helper text below controls fixed by environment variables; renders nothing for undefined names. */
export function EnvHint({ vars }: { vars: (string | undefined)[] }) {
  return vars.map(
    (name) =>
      name && (
        <p key={name} className="mt-1 text-xs break-all text-amber-300">
          Set by <code>{name}</code>
        </p>
      ),
  )
}
