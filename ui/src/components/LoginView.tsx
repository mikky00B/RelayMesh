import { useState } from 'react';
import { ArrowLeft, ArrowRight, Eye, EyeOff, Lock } from 'lucide-react';
import { loginOperator } from '../api';

interface Props {
  onSuccess: () => void;
  onNavigate: (path: string) => void;
  mode: 'local' | 'cloud';
}

export function LoginView({ onSuccess, onNavigate, mode }: Props) {
  const [password, setPassword] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(false);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!password || loading) return;
    setLoading(true);
    setError('');
    try {
      await loginOperator(password);
      onSuccess();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Sign in failed');
    } finally {
      setLoading(false);
    }
  };

  return (
    <div className="min-h-screen bg-[#09090b] text-zinc-100 flex flex-col items-center justify-center p-4">
      <div className="w-full max-w-[400px] space-y-6">
        <div className="flex flex-col items-center text-center space-y-3">
          <svg width="32" height="32" viewBox="0 0 20 20" fill="none" aria-hidden="true">
            <path d="M4 10L10 4L16 10L10 16L4 10Z" stroke="#52525b" strokeWidth="1.4" strokeLinejoin="round" />
            <path d="M10 4V16M4 10H16" stroke="#3f3f46" strokeWidth="1.2" />
            <circle cx="10" cy="4" r="2" fill="#fafafa" />
            <circle cx="16" cy="10" r="2" fill="#10b981" />
            <circle cx="10" cy="16" r="2" fill="#a1a1aa" />
            <circle cx="4" cy="10" r="2" fill="#a1a1aa" />
          </svg>
          <div>
            <h1 className="text-lg font-semibold tracking-tight text-zinc-50">
              Sign in to Mission Control
            </h1>
            <p className="text-xs text-zinc-400 mt-1">
              {mode === 'cloud'
                ? 'Enter your operator password to manage workspaces and resolve gates.'
                : 'Operator authentication is enabled for this local daemon.'}
            </p>
          </div>
        </div>

        <form
          onSubmit={handleSubmit}
          className="rounded-2xl border border-zinc-800 bg-[#111114] p-6 space-y-4 shadow-[0_24px_64px_rgba(0,0,0,0.55)]"
        >
          {error && (
            <div role="alert" className="rounded-lg border border-red-500/35 bg-red-500/10 px-3 py-2 text-xs text-red-200">
              {error}
            </div>
          )}

          <div className="space-y-1.5">
            <label htmlFor="operator-password" className="block text-xs font-medium text-zinc-300">
              Operator password
            </label>
            <div className="relative">
              <input
                id="operator-password"
                type={showPassword ? 'text' : 'password'}
                required
                autoFocus
                autoComplete="current-password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                placeholder="Enter operator password"
                className="w-full rounded-lg border border-zinc-700 bg-[#09090b] pl-3 pr-10 py-2.5 text-sm text-zinc-100 placeholder:text-zinc-600 focus:border-emerald-500"
              />
              <button
                type="button"
                onClick={() => setShowPassword((v) => !v)}
                aria-label={showPassword ? 'Hide password' : 'Show password'}
                className="absolute right-2.5 top-1/2 -translate-y-1/2 text-zinc-500 hover:text-zinc-200 cursor-pointer"
              >
                {showPassword ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
              </button>
            </div>
          </div>

          <button
            type="submit"
            disabled={loading}
            className="rm-btn w-full inline-flex items-center justify-center gap-2 rounded-lg bg-emerald-500 px-4 py-2.5 text-sm font-semibold text-zinc-950 hover:bg-emerald-400 disabled:opacity-50 cursor-pointer"
          >
            <Lock className="h-3.5 w-3.5" />
            <span>{loading ? 'Signing in…' : 'Sign In'}</span>
          </button>
        </form>

        <div className="flex items-center justify-between text-xs text-zinc-400 px-1">
          <button
            type="button"
            onClick={() => onNavigate('/')}
            className="inline-flex items-center gap-1 hover:text-zinc-200 cursor-pointer"
          >
            <ArrowLeft className="h-3 w-3" /> Back to Home
          </button>
          <button
            type="button"
            onClick={() => onNavigate('/demo')}
            className="inline-flex items-center gap-1 text-emerald-400 hover:text-emerald-300 cursor-pointer"
          >
            Explore Live Demo <ArrowRight className="h-3 w-3" />
          </button>
        </div>
      </div>
    </div>
  );
}
