import type { ComponentProps } from 'react'
import { Slot } from '@radix-ui/react-slot'
import { cva, type VariantProps } from 'class-variance-authority'
import { clsx } from 'clsx'
import { twMerge } from 'tailwind-merge'

const buttonVariants = cva('button', {
  variants: { variant: { default: 'primary', outline: 'outline', ghost: 'ghost', destructive: 'destructive' } },
  defaultVariants: { variant: 'default' },
})

type Props = ComponentProps<'button'> & VariantProps<typeof buttonVariants> & { asChild?: boolean }

export function Button({ className, variant, asChild, type = 'button', ...props }: Props) {
  const Component = asChild ? Slot : 'button'
  return <Component type={type} className={twMerge(clsx(buttonVariants({ variant }), className))} {...props} />
}
