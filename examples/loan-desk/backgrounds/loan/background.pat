-- background.pat for "Loan"

on openCard
  set loan to the current record
  set text "Due status" to dueLabel(loan)
  set isOut to loan.status is "out"
  set button "Mark returned".enabled to isOut
  set button "Extend 7 days".enabled to isOut and orZero(loan.extensions) < 2
  -- Reminders are for loans due within a day, or already late.
  set button "Send reminder".enabled to isOut and loan.dueDate is not empty
    and daysLeft(loan) <= 1
  set others to query "loan"
    where borrowerEmail is loan.borrowerEmail and id is not loan.id
    order by loanedOn desc
    limit 10
  set table "Borrower's other loans" to others
end openCard

on beforeSave
  -- Save sends beforeSave to the saved record's background, but `the current
  -- record` is whatever is on screen. Only check here when that is a loan;
  -- scripts saving a loan from another card call loanProblem themselves.
  if the current background is not background "loan" then
    return
  end if
  set problem to loanProblem(the current record)
  if problem is not empty then
    throw problem
  end if
end beforeSave
