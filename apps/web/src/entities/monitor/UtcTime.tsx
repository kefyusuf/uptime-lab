export function UtcTime({
  value,
  label,
  testId,
}: {
  value: string;
  label: string;
  testId?: string;
}) {
  return (
    <time dateTime={value} data-testid={testId}>
      <span className="sr-only">{label}: </span>
      {value.replace('T', ' ').replace(/Z$/, ' UTC')}
    </time>
  );
}
