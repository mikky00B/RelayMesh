import { useCallback, useEffect, useRef, useState } from 'react';
import { ArrowLeft, ArrowRight, ChevronDown, ChevronUp, Eye, EyeOff, Lock, Mail } from 'lucide-react';
import { loginOperator, requestAuthCode, verifyAuthCode } from '../api';
import type { AuthStatus } from '../types';

interface Props {
  authStatus: AuthStatus | null;
  initialMagicToken?: string;
  onSuccess: (defaultWorkspace?: string) => void;
  onNavigate: (path: string) => void;
}

const OTP_LENGTH = 6;

export function LoginView({ authStatus, initialMagicToken, onSuccess, onNavigate }: Props) {
  const mode = authStatus?.mode ?? 'cloud';
  const emailAuthEnabled = Boolean(authStatus?.email_auth_enabled);
  const passwordAuthEnabled = Boolean(authStatus?.password_auth_enabled ?? authStatus?.auth_enabled);

  const [step, setStep] = useState<'email' | 'code'>('email');
  const [email, setEmail] = useState('');
  const [digits, setDigits] = useState<string[]>(() => Array(OTP_LENGTH).fill(''));
  const [cooldown, setCooldown] = useState(0);
  const [showPasswordForm, setShowPasswordForm] = useState(!emailAuthEnabled);
  const [password, setPassword] = useState('');
  const [showPassword, setShowPassword] = useState(false);

  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [loading, setLoading] = useState(false);
  const [verifyingMagic, setVerifyingMagic] = useState(false);

  const otpRefs = useRef<(HTMLInputElement | null)[]>([]);
  const magicHandled = useRef(false);

  useEffect(() => {
    if (cooldown <= 0) return;
    const t = window.setTimeout(() => setCooldown((c) => Math.max(0, c - 1)), 1000);
    return () => window.clearTimeout(t);
  }, [cooldown]);

  useEffect(() => {
    if (step === 'code') {
      otpRefs.current[0]?.focus();
    }
  }, [step]);

  useEffect(() => {
    if (!initialMagicToken || magicHandled.current) return;
    magicHandled.current = true;
    window.history.replaceState({}, '', '/app');
    setVerifyingMagic(true);
    setError('');
    verifyAuthCode({ magic_token: initialMagicToken })
      .then((res) => {
        onSuccess(res.default_workspace);
      })
      .catch((err) => {
        setError(err instanceof Error ? err.message : 'Magic link is invalid or expired.');
      })
      .finally(() => {
        setVerifyingMagic(false);
      });
  }, [initialMagicToken, onSuccess]);

  const submitOTP = useCallback(
    async (code: string) => {
      if (code.length !== OTP_LENGTH || loading) return;
      setLoading(true);
      setError('');
      try {
        const res = await verifyAuthCode({ email: email.trim(), code });
        onSuccess(res.default_workspace);
      } catch (err) {
        setError(err instanceof Error ? err.message : 'Invalid or expired verification code');
        setDigits(Array(OTP_LENGTH).fill(''));
        otpRefs.current[0]?.focus();
      } finally {
        setLoading(false);
      }
    },
    [email, loading, onSuccess]
  );

  const handleRequestCode = async (e?: React.FormEvent) => {
    e?.preventDefault();
    const cleaned = email.trim();
    if (!cleaned || loading) return;
    setLoading(true);
    setError('');
    setNotice('');
    try {
      const res = await requestAuthCode(cleaned);
      setEmail(res.email);
      setStep('code');
      setDigits(Array(OTP_LENGTH).fill(''));
      setCooldown(30);
      setNotice(`We sent a 6-digit code and magic link to ${res.email}.`);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to send sign-in code');
    } finally {
      setLoading(false);
    }
  };

  const handleDigitChange = (idx: number, raw: string) => {
    const cleaned = raw.replace(/\D/g, '');
    if (!cleaned) {
      setDigits((prev) => {
        const next = [...prev];
        next[idx] = '';
        return next;
      });
      return;
    }
    if (cleaned.length > 1) {
      const next = [...digits];
      for (let i = 0; i < OTP_LENGTH - idx && i < cleaned.length; i++) {
        next[idx + i] = cleaned[i];
      }
      setDigits(next);
      const focusIdx = Math.min(OTP_LENGTH - 1, idx + cleaned.length);
      otpRefs.current[focusIdx]?.focus();
      const joined = next.join('');
      if (joined.length === OTP_LENGTH) void submitOTP(joined);
      return;
    }
    const next = [...digits];
    next[idx] = cleaned[0];
    setDigits(next);
    if (idx < OTP_LENGTH - 1) {
      otpRefs.current[idx + 1]?.focus();
    }
    const joined = next.join('');
    if (joined.length === OTP_LENGTH) {
      void submitOTP(joined);
    }
  };

  const handleDigitKeyDown = (idx: number, e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Backspace' && !digits[idx] && idx > 0) {
      otpRefs.current[idx - 1]?.focus();
    } else if (e.key === 'ArrowLeft' && idx > 0) {
      otpRefs.current[idx - 1]?.focus();
    } else if (e.key === 'ArrowRight' && idx < OTP_LENGTH - 1) {
      otpRefs.current[idx + 1]?.focus();
    }
  };

  const handleDigitPaste = (e: React.ClipboardEvent<HTMLInputElement>) => {
    const pasted = e.clipboardData.getData('text').replace(/\D/g, '').slice(0, OTP_LENGTH);
    if (!pasted) return;
    e.preventDefault();
    const next = Array(OTP_LENGTH).fill('');
    for (let i = 0; i < pasted.length; i++) {
      next[i] = pasted[i];
    }
    setDigits(next);
    const focusIdx = Math.min(OTP_LENGTH - 1, pasted.length);
    otpRefs.current[focusIdx]?.focus();
    if (pasted.length === OTP_LENGTH) {
      void submitOTP(pasted);
    }
  };

  const handlePasswordSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!password || loading) return;
    setLoading(true);
    setError('');
    try {
      const res = await loginOperator(password);
      onSuccess(res.default_workspace);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Sign in failed');
    } finally {
      setLoading(false);
    }
  };

  const codeValue = digits.join('');

  return (
    <div className="min-h-screen bg-[#09090b] text-zinc-100 flex flex-col items-center justify-center p-4">
      <div className="w-full max-w-[420px] space-y-6">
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
              {emailAuthEnabled ? 'Sign in to RelayMesh' : 'Sign in to Mission Control'}
            </h1>
            <p className="text-xs text-zinc-400 mt-1">
              {emailAuthEnabled
                ? 'Continue with email to open or create your isolated workspace.'
                : mode === 'cloud'
                  ? 'Enter your operator password to manage workspaces and resolve gates.'
                  : 'Operator authentication is enabled for this local daemon.'}
            </p>
          </div>
        </div>

        <div className="rounded-2xl border border-zinc-800 bg-[#111114] p-6 space-y-5 shadow-[0_24px_64px_rgba(0,0,0,0.55)]">
          {error && (
            <div role="alert" className="rounded-lg border border-red-500/35 bg-red-500/10 px-3 py-2 text-xs text-red-200">
              {error}
            </div>
          )}

          {verifyingMagic && (
            <div className="py-6 text-center space-y-2">
              <div className="text-sm font-medium text-zinc-100">Verifying your magic link…</div>
              <p className="text-xs text-zinc-400">Signing you in and preparing your workspace.</p>
            </div>
          )}

          {!verifyingMagic && emailAuthEnabled && step === 'email' && (
            <form onSubmit={(e) => void handleRequestCode(e)} className="space-y-4">
              <div className="space-y-1.5">
                <label htmlFor="auth-email" className="block text-xs font-medium text-zinc-300">
                  Email address
                </label>
                <input
                  id="auth-email"
                  type="email"
                  required
                  autoFocus
                  autoComplete="email"
                  value={email}
                  onChange={(e) => setEmail(e.target.value)}
                  placeholder="you@company.com"
                  className="w-full rounded-lg border border-zinc-700 bg-[#09090b] px-3 py-2.5 text-sm text-zinc-100 placeholder:text-zinc-600 focus:border-emerald-500"
                />
              </div>

              <button
                type="submit"
                disabled={loading}
                className="rm-btn w-full inline-flex items-center justify-center gap-2 rounded-lg bg-emerald-500 px-4 py-2.5 text-sm font-semibold text-zinc-950 hover:bg-emerald-400 disabled:opacity-50 cursor-pointer"
              >
                <Mail className="h-3.5 w-3.5" />
                <span>{loading ? 'Sending code…' : 'Continue with Email'}</span>
              </button>
              <p className="text-[11px] text-zinc-500 text-center">
                No password required. We’ll send a 6-digit code and a 1-click magic link.
              </p>
            </form>
          )}

          {!verifyingMagic && emailAuthEnabled && step === 'code' && (
            <form
              onSubmit={(e) => {
                e.preventDefault();
                void submitOTP(codeValue);
              }}
              className="space-y-4"
            >
              {notice && (
                <div className="rounded-lg border border-emerald-500/25 bg-emerald-500/10 px-3 py-2 text-xs text-emerald-200">
                  {notice}
                </div>
              )}

              <div className="space-y-2">
                <div className="flex items-center justify-between text-xs">
                  <span className="font-medium text-zinc-300">Enter 6-digit code</span>
                  <button
                    type="button"
                    onClick={() => {
                      setStep('email');
                      setError('');
                      setNotice('');
                    }}
                    className="text-zinc-400 hover:text-zinc-200 cursor-pointer"
                  >
                    Change email
                  </button>
                </div>

                <div className="grid grid-cols-6 gap-2" aria-label="6-digit verification code">
                  {digits.map((d, idx) => (
                    <input
                      key={idx}
                      ref={(el) => {
                        otpRefs.current[idx] = el;
                      }}
                      type="text"
                      inputMode="numeric"
                      autoComplete={idx === 0 ? 'one-time-code' : 'off'}
                      maxLength={6}
                      value={d}
                      onChange={(e) => handleDigitChange(idx, e.target.value)}
                      onKeyDown={(e) => handleDigitKeyDown(idx, e)}
                      onPaste={handleDigitPaste}
                      aria-label={`Digit ${idx + 1}`}
                      className="h-12 w-full rounded-lg border border-zinc-700 bg-[#09090b] text-center font-mono text-lg font-semibold text-zinc-50 tabular-nums focus:border-emerald-500"
                    />
                  ))}
                </div>
                <p className="text-[11px] text-zinc-500 text-center">
                  Or click the Magic Link inside the email to sign in automatically.
                </p>
              </div>

              <button
                type="submit"
                disabled={loading || codeValue.length !== OTP_LENGTH}
                className="rm-btn w-full inline-flex items-center justify-center gap-2 rounded-lg bg-emerald-500 px-4 py-2.5 text-sm font-semibold text-zinc-950 hover:bg-emerald-400 disabled:opacity-50 cursor-pointer"
              >
                <span>{loading ? 'Verifying…' : 'Verify & Open Workspace'}</span>
              </button>

              <div className="text-center">
                <button
                  type="button"
                  disabled={cooldown > 0 || loading}
                  onClick={() => void handleRequestCode()}
                  className="text-xs text-zinc-400 hover:text-zinc-200 disabled:text-zinc-600 cursor-pointer"
                >
                  {cooldown > 0 ? `Resend code in ${cooldown}s` : 'Resend code'}
                </button>
              </div>
            </form>
          )}

          {!verifyingMagic && passwordAuthEnabled && (
            <div className={emailAuthEnabled ? 'border-t border-zinc-800/90 pt-4 space-y-3' : ''}>
              {emailAuthEnabled && (
                <button
                  type="button"
                  onClick={() => setShowPasswordForm((v) => !v)}
                  className="w-full flex items-center justify-between text-xs text-zinc-400 hover:text-zinc-200 cursor-pointer"
                >
                  <span>Operator password sign-in</span>
                  {showPasswordForm ? <ChevronUp className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}
                </button>
              )}

              {showPasswordForm && (
                <form onSubmit={(e) => void handlePasswordSubmit(e)} className="space-y-3">
                  <div className="space-y-1.5">
                    <label htmlFor="operator-password" className="block text-xs font-medium text-zinc-300">
                      Operator password
                    </label>
                    <div className="relative">
                      <input
                        id="operator-password"
                        type={showPassword ? 'text' : 'password'}
                        required
                        autoFocus={!emailAuthEnabled}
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
                    className={`rm-btn w-full inline-flex items-center justify-center gap-2 rounded-lg px-4 py-2 text-xs font-semibold disabled:opacity-50 cursor-pointer ${
                      emailAuthEnabled
                        ? 'border border-zinc-700 bg-[#18181b] text-zinc-100 hover:bg-[#222226]'
                        : 'bg-emerald-500 text-zinc-950 hover:bg-emerald-400 text-sm py-2.5'
                    }`}
                  >
                    <Lock className="h-3.5 w-3.5" />
                    <span>{loading ? 'Signing in…' : 'Sign In as Operator'}</span>
                  </button>
                </form>
              )}
            </div>
          )}
        </div>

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
