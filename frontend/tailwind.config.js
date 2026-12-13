/** @type {import('tailwindcss').Config} */
export default {
  content: [
    "./index.html",
    "./src/**/*.{js,ts,jsx,tsx}",
  ],
  darkMode: 'class',
  theme: {
    extend: {
      colors: {
        background: '#000000',
        surface: {
          50: '#0d0d0f',
          100: '#0d0d0f',
          200: '#151518',
          300: '#29292e',
        },
        border: '#29292e',
        accent: {
          DEFAULT: '#2ce6c5',
          hover: '#69ebdc',
          dim: '#082623',
        },
        primary: {
          DEFAULT: '#13796f',
          hover: '#12665e',
        },
        success: '#10b981',
        warning: '#ffb020',
        danger: '#ff4757',
      },
      fontFamily: {
        mono: ['JetBrains Mono Variable', 'Menlo', 'monospace'],
        sans: ['Inter Variable', 'system-ui', '-apple-system', 'sans-serif'],
      },
    },
  },
  plugins: [],
}
