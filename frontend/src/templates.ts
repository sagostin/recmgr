// Starter scripts used when no AI writer is configured, or to start from scratch.
export const templates: Record<string, string> = {
  day: `# Welcome
Thank you for calling {{company}}.

[pause 500ms]

Your call is important to us.

# Menu
For sales, press 1.

[pause 500ms]

For support, press 2.

[pause 500ms]

For all other enquiries, please stay on the line.`,

  after_hours: `# Closed
Thank you for calling {{company}}. Our office is now closed.

[pause 500ms]

Our hours are {{business_hours}}.

# Options
To leave a message, please stay on the line.

[pause 500ms]

If this is an emergency, please call {{emergency_number}}.`,

  holiday: `# Holiday
Thank you for calling {{company}}. Our office is closed for {{holiday_name}}.

[pause 500ms]

We will reopen on {{reopen_date}}.

# Closing
Please leave a message and we will return your call when we are back. We wish you a happy holiday.`,

  lunch: `Thank you for calling {{company}}. Our team is on a short break and will be back at {{return_time}}.

[pause 500ms]

Please stay on the line to leave a message, or call back shortly.`,

  ivr_menu: `# Menu
For sales, press 1.

[pause 500ms]

For support, press 2.

[pause 500ms]

For accounts, press 3.

[pause 500ms]

To hear these options again, press star.`,

  hold: `Thank you for holding. Your call is important to us, and the next available member of our team will be with you shortly.

[pause 2s]

Did you know you can also reach us online at {{website}}?`,

  voicemail: `You have reached {{company}}. Please leave your name, number and a short message after the tone, and we will call you back as soon as we can.`,

  emergency: `Thank you for calling {{company}}. Due to unforeseen circumstances, our office is closed today.

[pause 500ms]

We apologise for any inconvenience. Please leave a message and we will return your call as soon as possible.`,
}
