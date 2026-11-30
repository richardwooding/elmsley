on click
  set loan to the current record
  if loan.status is not "out" then
    notify "This loan has been returned"
    return
  end if
  if loan.lastReminder is not empty and loan.lastReminder is the date then
    if not confirm(loan.borrower & " was already reminded today. Send another?") then
      return
    end if
  else if not confirm("Email " & loan.borrower & " about the " & loan.itemName & "?") then
    return
  end if
  if sendReminder(loan) then
    notify "Reminder sent to " & loan.borrowerEmail & " ("
      & plural(loan.reminders, "reminder") & " so far)"
  end if
  send openCard
end click
