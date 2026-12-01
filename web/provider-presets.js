/* Provider presets from bqread.
MIT License

Copyright (c) 2026 MangaQQQ

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
*/
export const providerPresets = [
  {"id": "openai", "name": "OpenAI", "protocol": "responses", "baseURL": "https://api.openai.com/v1", "models": ["chat-latest", "gpt-4", "gpt-4-turbo", "gpt-4.1", "gpt-4.1-mini", "gpt-4.1-nano", "gpt-4o", "gpt-4o-2024-05-13", "gpt-4o-2024-08-06", "gpt-4o-2024-11-20", "gpt-4o-mini", "gpt-5", "gpt-5-chat-latest", "gpt-5-mini", "gpt-5-nano", "gpt-5-pro", "gpt-5.1", "gpt-5.2", "gpt-5.2-pro", "gpt-5.3-codex", "gpt-5.3-codex-spark", "gpt-5.4", "gpt-5.4-mini", "gpt-5.4-nano", "gpt-5.4-pro", "gpt-5.5", "gpt-5.5-pro", "gpt-5.6-cyber", "gpt-5.6-luna", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-6-astra", "gpt-6-cyber", "gpt-6-luna", "gpt-6-sol", "gpt-6.1-sol", "gpt-6.1-terra", "gpt-6.2-astra", "gpt-6.2-sol", "gpt-daybreak-blue-latest", "gpt-daybreak-red-latest", "o1", "o1-pro", "o3", "o3-mini", "o3-pro", "o4-mini"]},
  {"id": "anthropic", "name": "Anthropic", "protocol": "anthropic-messages", "baseURL": "https://api.anthropic.com", "models": ["claude-fable-5", "claude-fable-5-1", "claude-fable-5-2", "claude-haiku-4-5", "claude-haiku-4-5-20251001", "claude-haiku-5-5", "claude-opus-4-5", "claude-opus-4-5-20251101", "claude-opus-4-6", "claude-opus-4-7", "claude-opus-4-8", "claude-opus-5", "claude-opus-5-5", "claude-sonnet-4-5", "claude-sonnet-4-5-20250929", "claude-sonnet-4-6", "claude-sonnet-5", "claude-sonnet-5-5"]},
  {"id": "google", "name": "Google Gemini", "protocol": "chat-completions", "baseURL": "https://generativelanguage.googleapis.com/v1beta/openai", "models": ["gemini-2.5-computer-use-preview-10-2025", "gemini-2.5-flash", "gemini-2.5-flash-lite", "gemini-2.5-pro", "gemini-3-flash-preview", "gemini-3.1-flash-lite", "gemini-3.1-flash-lite-preview", "gemini-3.1-pro-preview", "gemini-3.1-pro-preview-customtools", "gemini-3.5-flash", "gemini-3.5-flash-lite", "gemini-3.6-flash", "gemini-3.7-flash", "gemini-3.8-flash", "gemini-4-argon", "gemini-4-carbon", "gemini-4-hydrogen", "gemini-4-neon", "gemini-flash-latest", "gemini-flash-lite-latest", "gemini-pro-latest"]},
  {"id": "deepseek", "name": "DeepSeek", "protocol": "chat-completions", "baseURL": "https://api.deepseek.com", "models": ["deepseek-flash", "deepseek-v4-pro"]},
  {"id": "kimi-coding", "name": "Kimi Coding", "protocol": "chat-completions", "baseURL": "https://api.kimi.com/coding/v1", "models": ["k3", "k3-256k", "k3.1-pro", "k3.1-pro-highspeed", "kimi-for-coding", "kimi-for-coding-highspeed"]},
  {"id": "moonshotai", "name": "Moonshot AI", "protocol": "chat-completions", "baseURL": "https://api.moonshot.ai/v1", "models": ["kimi-k2.6", "kimi-k2.7-code", "kimi-k2.7-code-highspeed", "kimi-k3", "kimi-k3.1-pro", "kimi-k3.1-pro-highspeed"]},
  {"id": "moonshotai-cn", "name": "Moonshot AI（国内）", "protocol": "chat-completions", "baseURL": "https://api.moonshot.cn/v1", "models": ["kimi-k2.6", "kimi-k2.7-code", "kimi-k2.7-code-highspeed", "kimi-k3", "kimi-k3.1-pro", "kimi-k3.1-pro-highspeed"]},
  {"id": "xai", "name": "xAI", "protocol": "responses", "baseURL": "https://api.x.ai/v1", "models": ["grok-4.3", "grok-4.5", "grok-4.6", "grok-4.7"]},
  {"id": "xiaomi", "name": "小米 MiMo", "protocol": "chat-completions", "baseURL": "https://api.xiaomimimo.com/v1", "models": ["mimo-v2.6-flash", "mimo-v2.6-pro", "mimo-v2.6-pro-ultraspeed"]},
  {"id": "zai", "name": "Z.AI", "protocol": "chat-completions", "baseURL": "https://api.z.ai/api/coding/paas/v4", "models": ["glm-4.7", "glm-5-turbo", "glm-5.2", "glm-5.2-highspeed", "glm-5.3", "glm-5.3-flash", "glm-5.3-highspeed"]},
  {"id": "zai-coding-cn", "name": "智谱 Coding", "protocol": "chat-completions", "baseURL": "https://open.bigmodel.cn/api/coding/paas/v4", "models": ["glm-4.6v", "glm-5.3", "glm-5.3-flash", "glm-5.3-highspeed"]},
  {"id": "qwen-token-plan-cn", "name": "通义千问 Token Plan", "protocol": "chat-completions", "baseURL": "https://token-plan.maas.qianwenaiapi.com/compatible-mode/v1", "models": ["deepseek-v4-flash-0731", "deepseek-v4-pro", "deepseek-v4-pro-0813", "deepseek-v4.1-flash", "deepseek-v4.1-flash-1017", "glm-5", "glm-5.1", "glm-5.2", "glm-5.3", "kimi-k2.5", "kimi-k2.6", "kimi-k2.7-code", "MiniMax-M2.5", "qwen3.6-flash", "qwen3.6-plus", "qwen3.7-max", "qwen3.7-plus", "qwen3.8-flash", "qwen3.8-max", "qwen4-max-preview"]},
  {"id": "custom", "name": "自定义 API 服务", "protocol": "chat-completions", "baseURL": "", "models": []}
];
