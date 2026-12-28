import { Button } from 'erun-kit';
import * as React from 'react';

import { useAppDispatch } from '@/app/hooks';
import { loadReviewDiff } from '@/app/reviewThunks';
import type { DiffResult } from '@/types';

const pageSize = 50;

export function PreviouslyIgnored({
  group,
  envKey,
  loading,
  filter,
}: {
  group: NonNullable<DiffResult['previouslyIgnored']>;
  envKey: string;
  loading: boolean;
  filter: string;
}): React.ReactElement {
  const dispatch = useAppDispatch();
  const [open, setOpen] = React.useState(false);
  const [page, setPage] = React.useState(0);
  const paths =
    open && filter
      ? group.paths.filter((name) => name.toLowerCase().includes(filter))
      : group.paths;
  const start = Math.min(page, Math.max(0, Math.ceil(paths.length / pageSize) - 1)) * pageSize;
  return (
    <section className="mx-1.5 my-2 rounded-[var(--radius)] border border-border bg-muted/40 px-3 py-2 text-sm">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <Button
          type="button"
          variant="ghost"
          size="sm"
          aria-expanded={open}
          onClick={() => {
            setOpen(!open);
            setPage(0);
          }}
        >
          {open ? '▾' : '▸'} Previously ignored files ({group.paths.length.toLocaleString()})
        </Button>
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={loading}
          onClick={() => {
            void dispatch(
              loadReviewDiff({
                inclusion: { envKey, checkout: group.included ? '' : group.checkout },
              }),
            );
          }}
        >
          {group.included ? 'Group previously ignored files' : 'Show all untracked files'}
        </Button>
      </div>
      <p className="mt-1 break-all text-muted-foreground">
        These files match ignore rules from {group.from} and have modification times before the
        switch to {group.to}.{' '}
        {group.included ? 'Included in this review.' : 'Excluded from the change count.'}
      </p>
      {open && (
        <div>
          <ul className="my-2 space-y-1 break-all font-mono text-xs">
            {paths.slice(start, start + pageSize).map((name) => (
              <li key={name}>{name}</li>
            ))}
          </ul>
          <div className="flex items-center gap-2">
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={!start}
              onClick={() => {
                setPage(start / pageSize - 1);
              }}
            >
              Previous
            </Button>
            <span>
              {paths.length
                ? String(start + 1) +
                  '–' +
                  String(Math.min(paths.length, start + pageSize)) +
                  ' of ' +
                  String(paths.length)
                : 'No matching files'}
            </span>
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={start + pageSize >= paths.length}
              onClick={() => {
                setPage(start / pageSize + 1);
              }}
            >
              Next
            </Button>
          </div>
        </div>
      )}
    </section>
  );
}
