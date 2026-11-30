on click
  set overdue to query "loan"
    where status is "out" and dueDate < the date
    order by dueDate
  if overdue is empty then
    notify "Nothing is overdue"
    return
  end if

  -- Skip anyone already reminded today.
  set toRemind to []
  repeat for each loan in overdue
    if loan.lastReminder is empty or loan.lastReminder < the date then
      append(toRemind, loan)
    end if
  end repeat
  if toRemind is empty then
    notify "Everyone overdue has already been reminded today"
    return
  end if

  set names to []
  repeat for each loan in toRemind
    append(names, loan.borrower)
  end repeat
  if not confirm("Email " & plural(toRemind.length, "overdue borrower") & ": "
    & text.join(names, ", ") & "?") then
    return
  end if

  set sent to 0
  repeat for each loan in toRemind
    if sendReminder(loan) then
      set sent to sent + 1
    end if
  end repeat
  notify "Sent " & plural(sent, "reminder") & " of " & toRemind.length
  send refresh
end click
